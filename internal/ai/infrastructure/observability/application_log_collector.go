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
// 走厂商中立 LogSearchPort，不绑定具体后端。批次 F6c 起为多后端联邦：
// 在同一数据范围指纹组（owner_team+regions 完全一致）内查询全部真实后端并合并条目，
// 跨指纹组的后端不参与合并——保证证据详情回放的对象级数据范围校验不跨账号放大
// （组内任意成员账号对校验语义等价）。条目逐条携带后端归属，query.backends 记录逐后端账本。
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
		if len(scope.ResourceAttributes()) > 0 || len(scope.PodResourceAttributes()) > 0 {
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

	// 批次 F6c 联邦编排：按数据范围指纹（owner_team+regions）分组，只在组内合并；
	// 第一个含可查询后端的组成为联邦组，组内全部真实后端逐一查询并合并。
	scaffoldSkipped := false
	notConfigured := false
	// accessible 已按 provider/account_id 确定性排序；分组保持首次出现顺序。
	groups := make(map[string][]obsdomain.AccountSnapshot)
	groupOrder := make([]string, 0, 4)
	for _, account := range accessible {
		fp := applicationLogScopeFingerprint(account)
		if _, ok := groups[fp]; !ok {
			groupOrder = append(groupOrder, fp)
		}
		groups[fp] = append(groups[fp], account)
	}
	var federation []obsdomain.AccountSnapshot
	crossScopeQueryable := false
	for _, fp := range groupOrder {
		members := make([]obsdomain.AccountSnapshot, 0, len(groups[fp]))
		for _, account := range groups[fp] {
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
			members = append(members, account)
		}
		if len(members) == 0 {
			continue
		}
		if federation == nil {
			federation = members
			continue
		}
		// 后续组含可查询后端但被排除在合并外——如实披露。
		crossScopeQueryable = true
	}
	if crossScopeQueryable {
		result.Limitations = appendApplicationLogLimitation(result.Limitations, "cross_scope_backends_not_federated")
	}

	outcomes := make([]applicationLogBackendOutcome, 0, len(federation))
	for _, account := range federation {
		if ctx.Err() != nil {
			result.CollectionErrors = append(result.CollectionErrors, "context canceled")
			break
		}
		outcome := c.queryBackend(ctx, userID, account, q, limit, windows)
		result.Query.QueriesIssued += outcome.queries
		result.CollectionErrors = append(result.CollectionErrors, outcome.collectionErrors...)
		if outcome.fakeScaffold {
			scaffoldSkipped = true
		}
		outcomes = append(outcomes, outcome)
	}
	anyFakeExcluded := false
	for i := range outcomes {
		if outcomes[i].fakeExcluded {
			anyFakeExcluded = true
		}
	}
	if scaffoldSkipped || anyFakeExcluded {
		result.Limitations = appendApplicationLogLimitation(result.Limitations, "fake_scaffold_results_excluded")
	}

	merged, anyFailed, anySucceeded, budgetHit, droppedBySeverity, workloadEntries, matched := mergeApplicationLogOutcomes(outcomes, q, limit)
	for service := range matched {
		result.Query.MatchedServices = append(result.Query.MatchedServices, service)
	}
	sort.Strings(result.Query.MatchedServices)
	for _, outcome := range outcomes {
		if outcome.fakeScaffold || outcome.queries == 0 {
			continue
		}
		status := "empty"
		if outcome.queryFailed {
			status = "failed"
		} else if len(outcome.entries) > 0 {
			status = "ok"
		}
		result.Query.Backends = append(result.Query.Backends, aiapp.ApplicationLogBackendContribution{
			Provider: outcome.account.Provider, AccountID: outcome.account.AccountID,
			Status: status, Entries: len(outcome.entries), Queries: outcome.queries,
		})
	}

	if len(merged) == 0 {
		// 零条目的诚实语义（与 v1 单后端一致并扩展到联邦）：
		// 任一后端查询失败时不能把零条目伪装成“确定无日志”；全部可查询后端为
		// scaffold/未配置时按 unsupported 表达；全部失败为 error。
		if anySucceeded && !anyFailed {
			// 至少一个后端完整成功且无失败——确定无日志的合法空证据，落入下方 ok 组装。
		} else {
			if notConfigured && !scaffoldSkipped && len(result.CollectionErrors) == 0 && !anySucceeded {
				result.Status = aiapp.EvidenceStatusUnsupported
				result.Reason = "log backend is not configured: huawei lts requires lts_log_group_id and lts_log_stream_id"
				return result, nil
			}
			if scaffoldSkipped && len(result.CollectionErrors) == 0 && !anySucceeded {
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
	}

	// 主归属：确定性序第一个贡献后端（空结果时为第一个成功后端）；联邦组内成员
	// 共享同一数据范围指纹，任一成员对对象级校验语义等价（契约 ai-contract 应用日志节）。
	primary := pickApplicationLogPrimaryBackend(outcomes)
	if primary != nil {
		result.Provider = primary.account.Provider
		result.AccountID = primary.account.AccountID
		result.Query.BackendProvider = primary.account.Provider
		result.Query.BackendAccountID = primary.account.AccountID
	}
	result.Entries = merged
	result.Total = len(merged)
	for _, outcome := range outcomes {
		if outcome.truncated {
			result.Truncated = true
		}
	}
	if anyFailed {
		result.Limitations = appendApplicationLogLimitation(result.Limitations, "some_backends_failed")
	}
	if len(result.CollectionErrors) > 0 {
		result.Limitations = appendApplicationLogLimitation(result.Limitations, "some_service_queries_failed")
	}
	if budgetHit {
		result.Limitations = appendApplicationLogLimitation(result.Limitations, "query_budget_exhausted")
	}
	if droppedBySeverity > 0 {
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
	if len(result.Query.WorkloadScopes) > 0 && workloadEntries == 0 {
		result.Limitations = appendApplicationLogLimitation(result.Limitations, "no_entries_for_workload_scopes")
	}
	result.Status = aiapp.EvidenceStatusOK
	// ok 快照由 finalizer 统一 fail-closed 落库，采集器不回写 evidence_id。
	return result, nil
}

// applicationLogScopeFingerprint 计算账号的数据范围指纹：同指纹组内后端才可联邦合并，
// 保证证据详情对象级数据范围校验不跨账号放大（批次 F6c）。
func applicationLogScopeFingerprint(account obsdomain.AccountSnapshot) string {
	regions := append([]string(nil), account.Regions...)
	sort.Strings(regions)
	return account.OwnerTeam + "\x00" + strings.Join(regions, "\x01")
}

// pickApplicationLogPrimaryBackend 确定性序第一个有贡献条目的后端；全部为空时取第一个查询成功后端。
func pickApplicationLogPrimaryBackend(outcomes []applicationLogBackendOutcome) *applicationLogBackendOutcome {
	for i := range outcomes {
		if outcomes[i].querySucceeded && !outcomes[i].fakeScaffold && len(outcomes[i].entries) > 0 {
			return &outcomes[i]
		}
	}
	for i := range outcomes {
		if outcomes[i].querySucceeded && !outcomes[i].fakeScaffold {
			return &outcomes[i]
		}
	}
	return nil
}

// mergeApplicationLogOutcomes 联邦合并逐后端结果：跨后端去重（同秒+同级别+同正文，确定性序先入库者优先）、
// 全局级别过滤/关键字排序/截断。返回合并条目与各聚合信号。
func mergeApplicationLogOutcomes(outcomes []applicationLogBackendOutcome, q aiapp.ApplicationLogCollectQuery, limit int) (merged []aiapp.ApplicationLogEntry, anyFailed, anySucceeded, budgetHit bool, droppedBySeverity, workloadEntries int, matched map[string]bool) {
	matched = map[string]bool{}
	seen := map[string]bool{}
	merged = make([]aiapp.ApplicationLogEntry, 0, limit)
	truncatedByMerge := false
	for i := range outcomes {
		outcome := &outcomes[i]
		if outcome.fakeScaffold {
			continue
		}
		if outcome.queryFailed {
			anyFailed = true
		}
		if outcome.querySucceeded {
			anySucceeded = true
		}
		if outcome.queryBudgetHit {
			budgetHit = true
		}
		workloadEntries += outcome.workloadEntries
		for _, entry := range outcome.entries {
			key := applicationLogEntryDedupeKey(entry)
			if seen[key] {
				continue
			}
			seen[key] = true
			merged = append(merged, entry)
		}
	}
	// 级别过滤与关键字排序对联邦合并集全局生效（不再逐后端执行）；ranked 判定与 queryBackend 一致。
	ranked := len(q.Anchors) > 0 || q.MinSeverity != "" || len(q.Keywords) > 0
	if ranked {
		merged, droppedBySeverity = prepareApplicationLogEntries(merged, q.MinSeverity, q.Keywords)
	}
	if len(merged) > limit {
		merged = merged[:limit]
		truncatedByMerge = true
	}
	if truncatedByMerge {
		for i := range outcomes {
			outcomes[i].truncated = true
		}
	}
	for _, entry := range merged {
		if entry.MatchedWorkload == "" {
			matched[entry.Service] = true
		}
	}
	return merged, anyFailed, anySucceeded, budgetHit, droppedBySeverity, workloadEntries, matched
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
	issue := func(service string, attrs map[string]string, window aiapp.ApplicationLogWindow, workloadLabel string, podName string) {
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
			mapped.MatchedPod = podName
			// 批次 F6c：条目级后端归属在采集时确定（联邦合并后回放/审计可逐条核对来源）。
			mapped.BackendProvider = account.Provider
			mapped.BackendAccountID = account.AccountID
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
			issue("", attrs, window, scope.Label(), "")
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
			issue(service, nil, window, "", "")
		}
	}
	// 阶段 3：Pod 级 k8s 属性回退（前两阶段零命中时尝试；覆盖 k8sattributes 缺工作负载属性
	// 但存在 Pod 属性或 BarePod 场景）。
	if len(outcome.entries) == 0 && !outcome.queryFailed && !stop {
		for _, scope := range q.WorkloadScopes {
			attrs := scope.PodResourceAttributes()
			if len(attrs) == 0 {
				continue
			}
			for _, window := range windows {
				if stop {
					break
				}
				issue("", attrs, window, scope.Label(), scope.PodName)
			}
		}
	}
	// 批次 F6c：ranked 终态处理（级别过滤/关键字排序/截断/matched 重算）上移到联邦合并层，
	// queryBackend 只负责本后端的原始收集；非 ranked 旧模式仍按候选顺序填满 limit 即停。
	return outcome
}

// hasUsableWorkloadScope 判断是否存在可映射为资源属性过滤的工作负载锚定范围。
func hasUsableWorkloadScope(scopes []aiapp.ApplicationLogWorkloadScope) bool {
	for _, scope := range scopes {
		if len(scope.ResourceAttributes()) > 0 || len(scope.PodResourceAttributes()) > 0 {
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
