package observability

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
)

// 调用链证据采集（证据完备性 design §6.4/§7，P1-4b）：
// 在锚点窗口内检索命中本实例的 db span，并按 trace 扩展出入口与最长子 span。
//
// 安全硬约束：
//   - 实例私网 IP 只在内存命中阶段使用；绝不下推为查询过滤（query_params/summary 会随
//     obs_evidence_ref 持久化），绝不写入证据 payload/日志/审计；证据只记录命中方式。
//   - 不采集 db.statement（类型设计已排除），调用链形状足够定位，SQL 以 activity 摘要口径为准。
const (
	// traceEvidenceMaxSpans 是单次证据快照保留的命中 db span 上限。
	traceEvidenceMaxSpans = 20
	// traceMaxQueries 限制单个后端一次采集的查询总数（扫描 + 扩展），防止放大查询量。
	traceMaxQueries = 16
	// traceExpansionMaxTraces 是对多少条命中 span 做 trace 扩展查询（按时间序取前 N 条）。
	traceExpansionMaxTraces = 5
	// traceScanSpanLimit 是单次锚定扫描查询的 span 行数上限（内存命中前的候选集）。
	traceScanSpanLimit = 100
	// traceExpansionSpanLimit 是单次 trace 扩展查询的 span 行数上限。
	traceExpansionSpanLimit = 100
	// defaultTraceEvidenceTimeout 是 trace 证据采集的默认总超时。
	defaultTraceEvidenceTimeout = 60 * time.Second
	// traceCollectionSource 是 evidence.collection_source 的稳定值。
	traceCollectionSource = "observability_traces_db_span"
	// limitationTraceBackendScopingUnsupported 表示后端无法按工作负载/服务诚实聚焦
	// （华为 APM span 无服务名只有数字 ID，契约已登记），查询前跳过不发起必然失败的请求。
	limitationTraceBackendScopingUnsupported = "trace_backend_scoping_unsupported"
)

// TraceAccountLister 发现具备 trace 查询能力的 integration 账号。
type TraceAccountLister interface {
	ListTraceAccounts(ctx context.Context) ([]obsdomain.AccountSnapshot, error)
}

// TraceSearcher 是采集器依赖的最小 trace 查询面，由 observability QueryService 实现。
type TraceSearcher interface {
	QueryTraces(ctx context.Context, actor obsapp.Actor, q obsdomain.TraceQuery) (*obsapp.TraceQueryResult, error)
}

// TraceCollector 调用链证据采集器：经 observability QueryService 走厂商中立 TraceQueryPort。
// 与 ApplicationLogCollector 同一后端选择语义：不跨账号合并证据，只选择第一个当前用户
// 可访问且返回真实（非 fake scaffold）命中/干净空结果的后端。
type TraceCollector struct {
	accounts    TraceAccountLister
	query       TraceSearcher
	access      aiapp.AccountAccessAuthorizer
	coordinates aiapp.TraceInstanceCoordinateResolver
	timeout     time.Duration
}

func NewTraceCollector(accounts TraceAccountLister, query TraceSearcher, access aiapp.AccountAccessAuthorizer, coordinates aiapp.TraceInstanceCoordinateResolver, timeout time.Duration) *TraceCollector {
	if timeout <= 0 {
		timeout = defaultTraceEvidenceTimeout
	}
	return &TraceCollector{accounts: accounts, query: query, access: access, coordinates: coordinates, timeout: timeout}
}

var _ aiapp.TraceEvidencePort = (*TraceCollector)(nil)

// traceBackendOutcome 是一个后端账号的采集结果。
type traceBackendOutcome struct {
	account            obsdomain.AccountSnapshot
	hits               []aiapp.TraceDBSpan
	seen               map[string]int // traceID/spanID -> hits 下标（跨阶段去重，k8s 锚定优先）
	collectionErrors   []string
	querySucceeded     bool
	queryFailed        bool
	truncated          bool
	queries            int
	queryBudgetHit     bool
	hostnameSeen       bool
	expanded           int
	expansionBudgetHit bool
}

func (c *TraceCollector) CollectTraces(ctx context.Context, userID string, q aiapp.TraceEvidenceCollectQuery) (*aiapp.TraceEvidenceResult, error) {
	if c != nil && c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	result := &aiapp.TraceEvidenceResult{
		Status:           aiapp.EvidenceStatusError,
		SchemaVersion:    aiapp.TraceEvidenceSchemaV1,
		CollectionSource: traceCollectionSource,
		Limitations:      append([]string(nil), q.ResolutionLimitations...),
		Query: &aiapp.TraceEvidenceQueryContext{
			ServiceCandidates: append([]string(nil), q.ServiceCandidates...),
		},
	}
	if len(q.ServiceCandidateSources) > 0 {
		result.Query.ServiceCandidateSources = make(map[string]string, len(q.ServiceCandidateSources))
		for name, source := range q.ServiceCandidateSources {
			result.Query.ServiceCandidateSources[name] = source
		}
	}
	if c == nil || c.accounts == nil || c.query == nil {
		result.Reason = "trace collector is not configured"
		return result, nil
	}
	if len(q.ServiceCandidates) == 0 && !hasUsableWorkloadScope(q.WorkloadScopes) {
		result.Status = aiapp.EvidenceStatusSkipped
		result.Reason = "no service candidates or workload scopes derived from alert/sessions"
		return result, nil
	}
	if q.From <= 0 || q.To <= q.From {
		result.Status = aiapp.EvidenceStatusSkipped
		result.Reason = "invalid time window"
		return result, nil
	}
	windows := buildAnchorWindows(q.From, q.To, q.Anchors, q.AnchorWindowSeconds, maxApplicationLogWindows)
	if len(q.Anchors) > 0 {
		result.Query.Windows = windows
	}
	for _, scope := range q.WorkloadScopes {
		if len(scope.ResourceAttributes()) > 0 || len(scope.PodResourceAttributes()) > 0 {
			result.Query.WorkloadScopes = append(result.Query.WorkloadScopes, scope)
		}
	}

	// 实例坐标只在内存命中阶段使用：解析失败/为空时无法做任何诚实命中，
	// 不发起无意义的扫描查询（结果必然为空且会伪装成“无调用链”）。
	// 非 RDS 场景（ServiceScope）不依赖实例 IP，直接按服务/工作负载范围检索。
	ipSet := map[string]bool{}
	if q.ServiceScope {
		result.Query.MatchBasis = evidence.TraceMatchServiceScope
	} else {
		if c.coordinates == nil {
			result.Status = aiapp.EvidenceStatusSkipped
			result.Reason = "trace instance coordinate resolver is not configured"
			result.Limitations = appendTraceLimitation(result.Limitations, evidence.LimitationTraceInstanceIPUnknown)
			return result, nil
		}
		instanceIPs, err := c.coordinates.ResolveInstancePrivateIPs(ctx, q)
		if err != nil {
			result.Reason = "resolve instance private ips failed: " + evidenceErrorReason(err, "")
			result.Limitations = appendTraceLimitation(result.Limitations, evidence.LimitationTraceInstanceIPUnknown)
			return result, nil
		}
		ipSet = map[string]bool{}
		for _, ip := range instanceIPs {
			if trimmed := strings.TrimSpace(ip); trimmed != "" {
				ipSet[trimmed] = true
			}
		}
		if len(ipSet) == 0 {
			result.Status = aiapp.EvidenceStatusSkipped
			result.Reason = "instance has no resolvable private ip coordinates"
			result.Limitations = appendTraceLimitation(result.Limitations, evidence.LimitationTraceInstanceIPUnknown)
			return result, nil
		}
		result.Query.MatchBasis = evidence.TraceMatchPrivateIPLiteral
	}

	accounts, err := c.accounts.ListTraceAccounts(ctx)
	if err != nil {
		result.Reason = "list trace accounts failed: " + evidenceErrorReason(err, "")
		return result, nil
	}
	if len(accounts) == 0 {
		result.Status = aiapp.EvidenceStatusUnsupported
		result.Reason = "no trace-capable integration account configured"
		return result, nil
	}
	sort.SliceStable(accounts, func(i, j int) bool {
		if accounts[i].Provider == accounts[j].Provider {
			return accounts[i].AccountID < accounts[j].AccountID
		}
		return accounts[i].Provider < accounts[j].Provider
	})

	accessible := make([]obsdomain.AccountSnapshot, 0, len(accounts))
	deniedAccounts := 0
	for _, account := range accounts {
		if c.access != nil && strings.TrimSpace(userID) != "" {
			ref := aiapp.AccountRef{AccountID: account.AccountID, OwnerTeam: account.OwnerTeam, Regions: append([]string(nil), account.Regions...)}
			if err := c.access.Authorize(ctx, userID, ref); err != nil {
				deniedAccounts++
				continue
			}
		}
		accessible = append(accessible, account)
	}
	if len(accessible) == 0 {
		if deniedAccounts > 0 {
			result.Status = aiapp.EvidenceStatusPermissionDenied
			result.Reason = "no access to trace integration accounts"
			return result, nil
		}
		result.Status = aiapp.EvidenceStatusUnsupported
		result.Reason = "no accessible trace integration account configured"
		return result, nil
	}
	if deniedAccounts > 0 {
		result.Limitations = appendTraceLimitation(result.Limitations, "some_trace_accounts_skipped_by_data_scope")
	}

	var selected *traceBackendOutcome
	var emptySuccess *traceBackendOutcome
	scaffoldSkipped := false
	for _, account := range accessible {
		if ctx.Err() != nil {
			result.CollectionErrors = append(result.CollectionErrors, "context canceled")
			break
		}
		if strings.TrimSpace(account.CredentialRefID) == "" {
			// 与日志同一口径：无凭证材料可能回退 fake scaffold，必须在发起查询前排除。
			scaffoldSkipped = true
			continue
		}
		if account.Provider == "huawei_cloud" {
			// 华为 APM span 无服务名只有数字 ID，service/资源属性过滤均无诚实映射
			// （契约已登记）：无法聚焦到工作负载或服务，不发起必然失败或全量噪声的查询。
			result.Limitations = appendTraceLimitation(result.Limitations, limitationTraceBackendScopingUnsupported)
			continue
		}
		outcome := c.queryBackend(ctx, userID, account, q, windows, ipSet)
		result.Query.QueriesIssued += outcome.queries
		if !outcome.querySucceeded {
			result.CollectionErrors = append(result.CollectionErrors, outcome.collectionErrors...)
			continue
		}
		result.CollectionErrors = append(result.CollectionErrors, outcome.collectionErrors...)
		if len(outcome.hits) > 0 {
			selected = &outcome
			break
		}
		// 0 命中只有在本后端全部查询成功完成时，才能作为“窗口内确实无命中”的空证据。
		if !outcome.queryFailed && emptySuccess == nil {
			copy := outcome
			emptySuccess = &copy
		}
	}
	if selected == nil {
		selected = emptySuccess
	}
	if scaffoldSkipped {
		result.Limitations = appendTraceLimitation(result.Limitations, "fake_scaffold_results_excluded")
	}
	if selected == nil {
		if len(result.CollectionErrors) == 0 {
			result.CollectionErrors = append(result.CollectionErrors, "no real trace query succeeded")
		}
		result.Reason = "trace queries failed or incomplete"
		return result, nil
	}

	result.Provider = selected.account.Provider
	result.AccountID = selected.account.AccountID
	result.Query.BackendProvider = selected.account.Provider
	result.Query.BackendAccountID = selected.account.AccountID
	result.Spans = selected.hits
	result.OriginalCount = len(selected.hits)
	result.Truncated = selected.truncated
	if len(selected.collectionErrors) > 0 {
		result.Limitations = appendTraceLimitation(result.Limitations, evidence.LimitationTraceSomeQueriesFailed)
	}
	if selected.queryBudgetHit {
		result.Limitations = appendTraceLimitation(result.Limitations, evidence.LimitationTraceQueryBudgetExhausted)
	}
	if selected.expansionBudgetHit {
		result.Limitations = appendTraceLimitation(result.Limitations, evidence.LimitationTraceExpansionBudgetExhausted)
	}
	if selected.hostnameSeen {
		result.Limitations = appendTraceLimitation(result.Limitations, evidence.LimitationTraceHostnameUnresolved)
	}
	if len(result.Spans) == 0 {
		if q.ServiceScope {
			result.Limitations = appendTraceLimitation(result.Limitations, evidence.LimitationTraceNoSpansInWindow)
		} else {
			result.Limitations = appendTraceLimitation(result.Limitations, evidence.LimitationTraceNoDBSpansInWindow)
		}
	}
	result.Status = aiapp.EvidenceStatusOK
	// ok 快照由 finalizer 统一 fail-closed 落库，采集器不回写 evidence_id。
	return result, nil
}

// queryBackend 在单个后端执行两阶段锚定扫描：先工作负载资源属性过滤（k8sattributes，
// 不依赖自报名），再 service.name 精确候选；命中判定全部在内存完成。
func (c *TraceCollector) queryBackend(ctx context.Context, userID string, account obsdomain.AccountSnapshot, q aiapp.TraceEvidenceCollectQuery, windows []aiapp.ApplicationLogWindow, ipSet map[string]bool) traceBackendOutcome {
	outcome := traceBackendOutcome{account: account, hits: []aiapp.TraceDBSpan{}, seen: map[string]int{}}
	stop := false
	issue := func(service string, attrs map[string]string, window aiapp.ApplicationLogWindow, scope *aiapp.ApplicationLogWorkloadScope, podScoped bool) {
		if stop {
			return
		}
		if outcome.queries >= traceMaxQueries {
			outcome.truncated = true
			outcome.queryBudgetHit = true
			stop = true
			return
		}
		if ctx.Err() != nil {
			outcome.queryFailed = true
			outcome.collectionErrors = append(outcome.collectionErrors, "context canceled")
			stop = true
			return
		}
		outcome.queries++
		out, err := c.query.QueryTraces(ctx, obsapp.Actor{UserID: strings.TrimSpace(userID)}, obsdomain.TraceQuery{
			AccountID: account.AccountID, Provider: account.Provider,
			Service: service, From: window.From, To: window.To,
			Limit: traceScanSpanLimit, IncludeSpanAttributes: !q.ServiceScope,
			ResourceAttributes: attrs,
		})
		if err != nil {
			outcome.queryFailed = true
			target := account.Provider + "/" + service
			if scope != nil {
				target = account.Provider + "/" + scope.Label()
			}
			outcome.collectionErrors = append(outcome.collectionErrors, fmt.Sprintf("query traces %s failed: %s", target, evidenceErrorReason(err, "trace query failed")))
			return
		}
		if out == nil {
			return
		}
		outcome.querySucceeded = true
		for _, span := range out.Spans {
			outcome.consumeSpan(span, service, scope, ipSet, q.ServiceScope, podScoped)
		}
	}
	// 阶段 1：工作负载锚定检索（基础设施属性过滤，先于自报名候选）。
	for i := range q.WorkloadScopes {
		scope := q.WorkloadScopes[i]
		attrs := scope.ResourceAttributes()
		if len(attrs) == 0 {
			continue
		}
		for _, window := range windows {
			if stop {
				break
			}
			issue("", attrs, window, &scope, false)
		}
	}
	// 阶段 2：service.name 精确候选。
	for _, rawService := range q.ServiceCandidates {
		service := strings.TrimSpace(rawService)
		if service == "" {
			continue
		}
		for _, window := range windows {
			if stop {
				break
			}
			issue(service, nil, window, nil, false)
		}
	}
	// 阶段 3：Pod 级 k8s 属性回退（仅前两阶段零命中时尝试；覆盖 k8sattributes 缺工作负载属性
	// 但存在 Pod 属性或 BarePod 的场景）。
	if len(outcome.hits) == 0 && !outcome.queryFailed && !stop {
		for i := range q.WorkloadScopes {
			scope := q.WorkloadScopes[i]
			attrs := scope.PodResourceAttributes()
			if len(attrs) == 0 {
				continue
			}
			for _, window := range windows {
				if stop {
					break
				}
				issue("", attrs, window, &scope, true)
			}
		}
	}
	// 命中按时间序排列（事务时间线），限量保留。
	sort.SliceStable(outcome.hits, func(i, j int) bool { return outcome.hits[i].StartUnix < outcome.hits[j].StartUnix })
	if len(outcome.hits) > traceEvidenceMaxSpans {
		outcome.hits = outcome.hits[:traceEvidenceMaxSpans]
		outcome.truncated = true
	}
	c.expandHits(ctx, userID, account, q, &outcome)
	return outcome
}

func appendTraceLimitation(existing []string, limitation string) []string {
	for _, item := range existing {
		if item == limitation {
			return existing
		}
	}
	return append(existing, limitation)
}
