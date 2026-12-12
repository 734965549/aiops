package observability

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
)

// applicationLogMaxEntries 单次证据快照的日志条目上限。
// 与 db log 同一量级，控制快照体积与模型输入预算。
const (
	applicationLogMaxEntries     = 100
	defaultApplicationLogTimeout = 60 * time.Second
)

// LogAccountLister 发现具备日志查询能力的 integration 账号。
// 由装配层桥接 integration/observability 实现；v1 语义：返回全部可用
// 日志后端账号（当前为 signoz 类型），采集器再按当前用户数据范围过滤。
type LogAccountLister interface {
	ListLogAccounts(ctx context.Context) ([]obsdomain.AccountSnapshot, error)
}

// LogSearcher 是采集器依赖的最小日志查询面，由 observability QueryService 实现。
type LogSearcher interface {
	SearchLogs(ctx context.Context, actor obsapp.Actor, q obsdomain.LogQuery) (*obsapp.LogSearchResult, error)
}

// ApplicationLogCollector 应用日志证据采集器：经 observability QueryService
// 走厂商中立 LogSearchPort，不绑定具体后端。v1 不跨账号合并证据：
// 只选择第一个当前用户可访问且返回真实（非 fake scaffold）结果的后端，
// 保证证据详情回放能按单一来源账号做对象级数据范围校验。
type ApplicationLogCollector struct {
	accounts LogAccountLister
	query    LogSearcher
	access   aiapp.AccountAccessAuthorizer
	timeout  time.Duration
}

func NewApplicationLogCollector(accounts LogAccountLister, query LogSearcher, access aiapp.AccountAccessAuthorizer, timeout time.Duration) *ApplicationLogCollector {
	if timeout <= 0 {
		timeout = defaultApplicationLogTimeout
	}
	return &ApplicationLogCollector{accounts: accounts, query: query, access: access, timeout: timeout}
}

var _ aiapp.ApplicationLogEvidencePort = (*ApplicationLogCollector)(nil)

type applicationLogBackendOutcome struct {
	account           obsdomain.AccountSnapshot
	entries           []aiapp.ApplicationLogEntry
	matched           map[string]bool
	collectionErrors  []string
	querySucceeded    bool
	queryFailed       bool
	fakeScaffold      bool
	fakeExcluded      bool
	truncated         bool
	queries           int
	droppedBySeverity int
	queryBudgetHit    bool
	// workloadEntries 是工作负载锚定检索（P1-4）贡献的条目数；scope 可查但该计数为 0
	// 说明锚定检索无命中（k8sattributes 缺失或窗口内确实无日志），以 limitation 如实区分。
	workloadEntries int
	// seen 跨“工作负载锚定 + 服务候选”两个阶段去重（同秒同级别同正文视为同一条），保留先入库者。
	seen map[string]bool
}

func (c *ApplicationLogCollector) CollectApplicationLogs(ctx context.Context, userID string, q aiapp.ApplicationLogCollectQuery) (*aiapp.ApplicationLogEvidenceResult, error) {
	if c != nil && c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	result := &aiapp.ApplicationLogEvidenceResult{
		Status:        aiapp.EvidenceStatusError,
		SchemaVersion: aiapp.ApplicationLogEvidenceSchemaVersion,
		Limitations:   append([]string(nil), q.ResolutionLimitations...),
		Query: &aiapp.ApplicationLogQueryContext{
			ServiceCandidates: append([]string(nil), q.ServiceCandidates...),
			WindowFrom:        q.From, WindowTo: q.To,
		},
	}
	if len(q.ServiceCandidateSources) > 0 {
		result.Query.ServiceCandidateSources = make(map[string]string, len(q.ServiceCandidateSources))
		for name, source := range q.ServiceCandidateSources {
			result.Query.ServiceCandidateSources[name] = source
		}
	}
	if len(q.ServiceCandidateTrustLevels) > 0 {
		result.Query.ServiceCandidateTrustLevels = make(map[string]string, len(q.ServiceCandidateTrustLevels))
		for name, level := range q.ServiceCandidateTrustLevels {
			result.Query.ServiceCandidateTrustLevels[name] = level
		}
	}
	if c == nil || c.accounts == nil || c.query == nil {
		result.Reason = "application log collector is not configured"
		return result, nil
	}
	if len(q.ServiceCandidates) == 0 && !hasUsableWorkloadScope(q.WorkloadScopes) {
		result.Status = aiapp.EvidenceStatusSkipped
		result.Reason = "no service candidates derived from alert/sessions"
		return result, nil
	}
	if q.From <= 0 || q.To <= q.From {
		result.Status = aiapp.EvidenceStatusSkipped
		result.Reason = "invalid time window"
		return result, nil
	}
	limit := q.Limit
	if limit <= 0 || limit > applicationLogMaxEntries {
		limit = applicationLogMaxEntries
	}
	result.Query.Limit = limit
	windows := buildApplicationLogWindows(q)
	if len(q.Anchors) > 0 {
		result.Query.Windows = windows
	}
	result.Query.MinSeverity = q.MinSeverity
	result.Query.Keywords = append([]string(nil), q.Keywords...)
	for _, scope := range q.WorkloadScopes {
		if len(scope.ResourceAttributes()) > 0 {
			result.Query.WorkloadScopes = append(result.Query.WorkloadScopes, scope)
		}
	}
	accounts, err := c.accounts.ListLogAccounts(ctx)
	if err != nil {
		result.Reason = "list log accounts failed: " + evidenceErrorReason(err, "")
		return result, nil
	}
	if len(accounts) == 0 {
		result.Status = aiapp.EvidenceStatusUnsupported
		result.Reason = "no log-capable integration account configured"
		return result, nil
	}
	// 账号数据库没有业务意义上的优先级字段；按 provider/account_id 排序使
	// 单后端选择与 query_hash/审计在相同配置下保持确定性。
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
			result.Reason = "no access to log integration accounts"
			return result, nil
		}
		result.Status = aiapp.EvidenceStatusUnsupported
		result.Reason = "no accessible log integration account configured"
		return result, nil
	}
	if deniedAccounts > 0 {
		result.Limitations = appendApplicationLogLimitation(result.Limitations, "some_log_accounts_skipped_by_data_scope")
	}

	var selected *applicationLogBackendOutcome
	var emptySuccess *applicationLogBackendOutcome
	scaffoldSkipped := false
	notConfigured := false
	for _, account := range accessible {
		if ctx.Err() != nil {
			result.CollectionErrors = append(result.CollectionErrors, "context canceled")
			break
		}
		if strings.TrimSpace(account.CredentialRefID) == "" {
			// QueryService 在无凭证材料时可能回退 fake scaffold。生产诊断不能依赖
			// 响应标签事后辨认，必须在发起查询前排除无凭证账号。
			scaffoldSkipped = true
			continue
		}
		if reason := logBackendNotConfigured(account); reason != "" {
			// 未配置不是查询失败：不发起必然失败的查询，不计 collection_errors，只留 limitation 供缺口码使用。
			notConfigured = true
			result.Limitations = appendApplicationLogLimitation(result.Limitations, reason)
			continue
		}
		outcome := c.queryBackend(ctx, userID, account, q, limit, windows)
		result.Query.QueriesIssued += outcome.queries
		result.CollectionErrors = append(result.CollectionErrors, outcome.collectionErrors...)
		if outcome.fakeScaffold {
			scaffoldSkipped = true
			continue
		}
		if !outcome.querySucceeded {
			continue
		}
		if len(outcome.entries) > 0 {
			selected = &outcome
			break
		}
		// 0 条日志只有在本后端所有候选查询都成功完成时，才能作为“精确候选未命中”
		// 的空证据；任一候选查询失败时不能把它伪装成确定无日志。
		if !outcome.queryFailed && emptySuccess == nil {
			copy := outcome
			emptySuccess = &copy
		}
	}
	if selected == nil {
		selected = emptySuccess
	}
	if scaffoldSkipped || (selected != nil && selected.fakeExcluded) {
		result.Limitations = appendApplicationLogLimitation(result.Limitations, "fake_scaffold_results_excluded")
	}
	if selected == nil {
		if notConfigured && !scaffoldSkipped && len(result.CollectionErrors) == 0 {
			result.Status = aiapp.EvidenceStatusUnsupported
			result.Reason = "log backend is not configured: huawei lts requires lts_log_group_id and lts_log_stream_id"
			return result, nil
		}
		if scaffoldSkipped && len(result.CollectionErrors) == 0 {
			result.Status = aiapp.EvidenceStatusUnsupported
			result.Reason = "no real log backend configured"
			return result, nil
		}
		if len(result.CollectionErrors) == 0 {
			result.CollectionErrors = append(result.CollectionErrors, "no real log query succeeded")
		}
		result.Reason = "log queries failed or incomplete"
		return result, nil
	}

	result.Provider = selected.account.Provider
	result.AccountID = selected.account.AccountID
	result.Query.BackendProvider = selected.account.Provider
	result.Query.BackendAccountID = selected.account.AccountID
	for service := range selected.matched {
		result.Query.MatchedServices = append(result.Query.MatchedServices, service)
	}
	sort.Strings(result.Query.MatchedServices)
	result.Entries = selected.entries
	result.Total = len(selected.entries)
	result.Truncated = selected.truncated
	if len(selected.collectionErrors) > 0 {
		result.Limitations = appendApplicationLogLimitation(result.Limitations, "some_service_queries_failed")
	}
	if selected.queryBudgetHit {
		result.Limitations = appendApplicationLogLimitation(result.Limitations, "query_budget_exhausted")
	}
	if selected.droppedBySeverity > 0 {
		result.Limitations = appendApplicationLogLimitation(result.Limitations, "min_severity_filtered_locally")
	}
	if len(result.Entries) == 0 {
		if len(q.ServiceCandidates) > 0 {
			result.Limitations = appendApplicationLogLimitation(result.Limitations, "no_entries_for_exact_service_candidates")
		}
		if q.MinSeverity != "" {
			result.Limitations = appendApplicationLogLimitation(result.Limitations, "no_entries_at_or_above_min_severity")
		}
	}
	if len(result.Query.WorkloadScopes) > 0 && selected.workloadEntries == 0 {
		result.Limitations = appendApplicationLogLimitation(result.Limitations, "no_entries_for_workload_scopes")
	}
	result.Status = aiapp.EvidenceStatusOK
	// ok 快照由 finalizer 统一 fail-closed 落库，采集器不回写 evidence_id。
	return result, nil
}

func (c *ApplicationLogCollector) queryBackend(ctx context.Context, userID string, account obsdomain.AccountSnapshot, q aiapp.ApplicationLogCollectQuery, limit int, windows []aiapp.ApplicationLogWindow) applicationLogBackendOutcome {
	outcome := applicationLogBackendOutcome{
		account: account, entries: []aiapp.ApplicationLogEntry{}, matched: map[string]bool{}, seen: map[string]bool{},
	}
	// ranked 模式（有锚点/级别/关键字提示）先全量收集再排序截断，避免靠前窗口的噪声挤掉后面窗口的信号；
	// 旧模式保持按候选顺序填满 limit 即停。
	ranked := len(q.Anchors) > 0 || q.MinSeverity != "" || len(q.Keywords) > 0
	stop := false
	// issue 在两个检索阶段间共享：预算/计数/错误口径一致。service 为空表示不过滤服务名
	// （工作负载锚定检索）；workloadLabel 非空时条目以 matched_workload 标注（查询时归属，不依赖响应投影）。
	issue := func(service string, attrs map[string]string, window aiapp.ApplicationLogWindow, workloadLabel string) {
		if stop {
			return
		}
		if outcome.queries >= applicationLogMaxQueries {
			outcome.truncated = true
			outcome.queryBudgetHit = true
			stop = true
			return
		}
		if !ranked && len(outcome.entries) >= limit {
			outcome.truncated = true
			stop = true
			return
		}
		if ctx.Err() != nil {
			outcome.queryFailed = true
			outcome.collectionErrors = append(outcome.collectionErrors, "context canceled")
			stop = true
			return
		}
		queryLimit := limit
		if !ranked {
			queryLimit = limit - len(outcome.entries)
		}
		outcome.queries++
		out, err := c.query.SearchLogs(ctx, obsapp.Actor{UserID: strings.TrimSpace(userID)}, obsdomain.LogQuery{
			AccountID: account.AccountID,
			Provider:  account.Provider,
			Service:   service,
			From:      window.From, To: window.To,
			Limit:              queryLimit,
			MinSeverity:        q.MinSeverity,
			ResourceAttributes: attrs,
		})
		if err != nil {
			outcome.queryFailed = true
			target := account.Provider + "/" + service
			if workloadLabel != "" {
				target = account.Provider + "/" + workloadLabel
			}
			outcome.collectionErrors = append(outcome.collectionErrors, fmt.Sprintf("search logs %s failed: %s", target, evidenceErrorReason(err, "log query failed")))
			return
		}
		if out == nil {
			return
		}
		outcome.querySucceeded = true
		realEntries := make([]obsdomain.LogEntry, 0, len(out.Entries))
		for _, entry := range out.Entries {
			if isFakeScaffoldLogEntry(entry) {
				outcome.fakeExcluded = true
				continue
			}
			realEntries = append(realEntries, entry)
		}
		if len(out.Entries) > 0 && len(realEntries) == 0 {
			// fake Provider 对每个服务都返回确定性样本；它只能用于 API scaffold，
			// 不能成为生产诊断事实来源。整个账号按 scaffold 跳过，继续探测下一个真实后端。
			outcome.fakeScaffold = true
			stop = true
			return
		}
		for _, entry := range realEntries {
			if !ranked && len(outcome.entries) >= limit {
				outcome.truncated = true
				break
			}
			mapped := mapApplicationLogEntry(entry)
			if mapped.Service == "" && service != "" {
				// 后端按 exact service.name 过滤；响应未投影资源属性时仍可安全回填查询服务名。
				mapped.Service = service
			}
			mapped.MatchedWorkload = workloadLabel
			key := applicationLogEntryDedupeKey(mapped)
			if outcome.seen[key] {
				continue
			}
			outcome.seen[key] = true
			outcome.entries = append(outcome.entries, mapped)
			if workloadLabel != "" {
				outcome.workloadEntries++
			} else {
				outcome.matched[mapped.Service] = true
			}
		}
	}
	// 阶段 1（P1-4）：工作负载锚定检索——按 k8sattributes 资源属性过滤，不依赖任何自报名称，
	// 先于 service.name 精确候选发出（身份锚定优先级最高）。scope 无法映射属性键时跳过。
	for _, scope := range q.WorkloadScopes {
		attrs := scope.ResourceAttributes()
		if len(attrs) == 0 {
			continue
		}
		for _, window := range windows {
			if stop {
				break
			}
			issue("", attrs, window, scope.Label())
		}
	}
	// 阶段 2：service.name 精确候选（既有路径）。
	for _, rawService := range q.ServiceCandidates {
		service := strings.TrimSpace(rawService)
		if service == "" {
			continue
		}
		for _, window := range windows {
			if stop {
				break
			}
			issue(service, nil, window, "")
		}
	}
	if ranked {
		outcome.entries, outcome.droppedBySeverity = prepareApplicationLogEntries(outcome.entries, q.MinSeverity, q.Keywords)
		if len(outcome.entries) > limit {
			outcome.entries = outcome.entries[:limit]
			outcome.truncated = true
		}
		outcome.matched = map[string]bool{}
		for _, entry := range outcome.entries {
			if entry.MatchedWorkload == "" {
				outcome.matched[entry.Service] = true
			}
		}
	}
	return outcome
}

// hasUsableWorkloadScope 判断是否存在可映射为资源属性过滤的工作负载锚定范围。
func hasUsableWorkloadScope(scopes []aiapp.ApplicationLogWorkloadScope) bool {
	for _, scope := range scopes {
		if len(scope.ResourceAttributes()) > 0 {
			return true
		}
	}
	return false
}

// applicationLogEntryDedupeKey 跨检索阶段去重：同一秒、同级别、同正文摘要视为同一条日志。
// 服务名不进键——服务候选与工作负载锚定可能以不同 service 标注命中同一条（投影缺失时一个为空）。
func applicationLogEntryDedupeKey(entry aiapp.ApplicationLogEntry) string {
	return entry.Timestamp + "\x00" + entry.Severity + "\x00" + entry.BodySummary
}

func isFakeScaffoldLogEntry(entry obsdomain.LogEntry) bool {
	return strings.EqualFold(strings.TrimSpace(entry.Labels["fake"]), "true")
}

func appendApplicationLogLimitation(existing []string, limitation string) []string {
	for _, item := range existing {
		if item == limitation {
			return existing
		}
	}
	return append(existing, limitation)
}
