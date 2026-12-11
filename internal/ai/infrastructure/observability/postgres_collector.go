package observability

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	huawei "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	apperr "github.com/734965549/aiops/pkg/errors"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

const (
	defaultPostgresEvidenceTimeout = 15 * time.Second
	defaultPostgresHistoryRowLimit = 2000
	postgresHistoryPageLimit       = 1000
	postgresHistoryMaxWindow       = 7 * 24 * 60 * 60
	postgresDBLogPageLimit         = 50
	postgresDBLogMaxRows           = 50
	applicationLogMaxCandidates    = 8
)

var postgresInstanceIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,128}$`)

// AKSKResolver 从 Integration 凭据引用解析华为 AK/SK。
type AKSKResolver interface {
	ResolveAKSK(ctx context.Context, account obsdomain.AccountSnapshot) (huawei.AKSKCredential, error)
}

// PostgresCollector 复用现有云账号采集 RDS 历史会话、等待事件、Top SQL 与慢日志/错误日志。
type PostgresCollector struct {
	accounts        AccountResolver
	credentials     AKSKResolver
	history         huawei.RDSHistoryClient
	logs            huawei.RDSLogClient
	accountAccess   aiapp.AccountAccessAuthorizer
	timeout         time.Duration
	appLogs         aiapp.ApplicationLogEvidencePort
	serviceResolver aiapp.ApplicationLogServiceResolver
	ipMatcher       aiapp.SessionResourceIPMatcher
	historyRowLimit int
}

// SetApplicationLogEvidence 注入厂商中立应用日志采集端口。
// 可选依赖：未注入时应用日志证据缺席（覆盖度按缺失评估），
// 不影响历史会话/db log 主链路；保持既有构造调用与测试桩兼容。
func (c *PostgresCollector) SetApplicationLogEvidence(port aiapp.ApplicationLogEvidencePort) {
	c.appLogs = port
}

// SetApplicationLogServiceResolver 注入 CMDB 依赖+别名候选解析能力。可选依赖：
// 未注入或解析失败时仍保留会话 application_name 精确候选，不让 CMDB 缺口阻断证据链。
func (c *PostgresCollector) SetApplicationLogServiceResolver(resolver aiapp.ApplicationLogServiceResolver) {
	c.serviceResolver = resolver
}

// SetSessionIPMatcher 注入采集时私网 IP 精确匹配端口（可选；未配置时跳过决策 4 关联）。
func (c *PostgresCollector) SetSessionIPMatcher(matcher aiapp.SessionResourceIPMatcher) {
	c.ipMatcher = matcher
}

func NewPostgresCollector(accounts AccountResolver, credentials AKSKResolver, history huawei.RDSHistoryClient, logs huawei.RDSLogClient, accountAccess aiapp.AccountAccessAuthorizer, timeout time.Duration) *PostgresCollector {
	if history == nil {
		history = huawei.NewRDSHistoryClient()
	}
	if logs == nil {
		logs = huawei.NewRDSLogClient()
	}
	if timeout <= 0 {
		timeout = defaultPostgresEvidenceTimeout
	}
	return &PostgresCollector{
		accounts: accounts, credentials: credentials, history: history, logs: logs,
		accountAccess: accountAccess, timeout: timeout, historyRowLimit: defaultPostgresHistoryRowLimit,
	}
}

// SetHistoryRowLimit 配置历史会话/等待事件/Top SQL 每类分页拉取行数上限。
// <=0 时恢复默认 2000；实际拉取仍受 collector 总超时约束。
func (c *PostgresCollector) SetHistoryRowLimit(limit int) {
	if c == nil {
		return
	}
	if limit <= 0 {
		limit = defaultPostgresHistoryRowLimit
	}
	c.historyRowLimit = limit
}

func (c *PostgresCollector) effectiveHistoryRowLimit() int {
	if c == nil || c.historyRowLimit <= 0 {
		return defaultPostgresHistoryRowLimit
	}
	return c.historyRowLimit
}

var _ aiapp.PostgresEvidencePort = (*PostgresCollector)(nil)

func (c *PostgresCollector) Collect(ctx context.Context, userID string, q aiapp.PostgresEvidenceQuery) (*aiapp.PostgresEvidenceResult, error) {
	if c == nil || c.accounts == nil || c.credentials == nil || c.history == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "postgres evidence collector is not configured")
	}
	q = normalizePostgresEvidenceQuery(q, c.effectiveHistoryRowLimit())
	if reason := validatePostgresEvidenceQuery(q); reason != "" {
		return degradedPostgresEvidence(aiapp.EvidenceStatusSkipped, reason, q), nil
	}
	snapshot, err := c.accounts.ResolveAccount(ctx, q.AccountID)
	if err != nil {
		return degradedPostgresEvidence(aiapp.EvidenceStatusError, evidenceErrorReason(err, "resolve integration account failed"), q), nil
	}
	if snapshot == nil {
		return degradedPostgresEvidence(aiapp.EvidenceStatusError, "integration account not found", q), nil
	}
	if snapshot.AuthType != "ak_sk" {
		return degradedPostgresEvidence(aiapp.EvidenceStatusUnsupported, "rds history session analysis requires ak_sk auth", q), nil
	}
	if c.accountAccess != nil && strings.TrimSpace(userID) != "" {
		ref := aiapp.AccountRef{AccountID: snapshot.AccountID, OwnerTeam: snapshot.OwnerTeam, Regions: append([]string(nil), snapshot.Regions...)}
		if err := c.accountAccess.Authorize(ctx, userID, ref); err != nil {
			return degradedPostgresEvidence(aiapp.EvidenceStatusPermissionDenied, "no access to integration account for postgres evidence", q), nil
		}
	}
	q.ProjectID = resolvePostgresProjectID(snapshot, q)
	if q.ProjectID == "" {
		return degradedPostgresEvidence(aiapp.EvidenceStatusError, "project_id is required", q), nil
	}
	cred, err := c.credentials.ResolveAKSK(ctx, *snapshot)
	if err != nil {
		return degradedPostgresEvidence(aiapp.EvidenceStatusError, evidenceErrorReason(err, "resolve huawei credential failed"), q), nil
	}
	queryCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	out := &aiapp.PostgresEvidenceResult{
		Status: aiapp.EvidenceStatusOK, Provider: snapshot.Provider,
		ProjectID: q.ProjectID, ResourceID: q.ResourceID, InstanceID: q.InstanceID,
		WindowStart: q.From, WindowEnd: q.To, CollectedAt: time.Now().Unix(),
		PullLimit: q.Limit,
	}
	timezoneCtx, timezoneCancel := context.WithTimeout(queryCtx, postgresTimezoneLookupTimeout(c.timeout))
	sampleLoc, sampleTimezone, timezoneResolved := resolvePostgresSampleTimeLocation(timezoneCtx, c.history, cred, q.ProjectID, q.Region, q.InstanceID)
	timezoneCancel()
	if timezoneResolved {
		out.SampleTimeTimezone = sampleTimezone
	} else {
		out.Limitations = append(out.Limitations, postgresSampleTimeTimezoneUnresolved)
	}
	sessions, sessionTotal, err := fetchHistoryPages(queryCtx, q.Limit, func(offset, limit int32) ([]rdsmodel.Session, int32, error) {
		return c.history.ListSessions(queryCtx, cred, q.ProjectID, q.Region, q.InstanceID, q.From*1000, q.To*1000, offset, limit)
	})
	sessionPullErr := ""
	if err != nil {
		reason := evidenceErrorReason(err, "rds history session query failed")
		if errors.Is(queryCtx.Err(), context.DeadlineExceeded) {
			reason = "rds history session query timeout"
		}
		if len(sessions) == 0 {
			return degradedPostgresEvidence(postgresStatusForError(err), reason, q), nil
		}
		// 已经拉到的分页是真实现场的一部分：保留并显式标记 truncated/collection_errors，
		// 避免超时把可诊断的半份现场丢弃，也避免模型误以为窗口完整。
		sessionPullErr = reason
	}
	out.SessionTotalCount = sessionTotal
	out.SessionResourceMatches = c.matchSessionResources(ctx, userID, q, sessions)
	for _, item := range sessions {
		out.Sessions = append(out.Sessions, mapPostgresSession(item, sampleLoc))
	}
	out.Truncated = postgresHistoryTruncated(sessionTotal, len(sessions), q.Limit)
	if sessionPullErr != "" {
		out.Truncated = true
		out.CollectionErrors = append(out.CollectionErrors, "sessions:"+sessionPullErr)
	}
	waitEvents, waitTotal, err := fetchHistoryPages(queryCtx, q.Limit, func(offset, limit int32) ([]rdsmodel.Event, int32, error) {
		return c.history.ListWaitEvents(queryCtx, cred, q.ProjectID, q.Region, q.InstanceID, q.From*1000, q.To*1000, offset, limit)
	})
	if err != nil {
		reason := evidenceErrorReason(err, "rds history wait event query failed")
		out.CollectionErrors = append(out.CollectionErrors, "wait_events:"+reason)
		if len(waitEvents) == 0 {
			out.MissingEvidence = appendPostgresMissing(out.MissingEvidence, "postgres_wait_events")
		}
	}
	if len(waitEvents) > 0 {
		out.WaitEventTotalCount = waitTotal
		for _, item := range waitEvents {
			out.WaitEvents = append(out.WaitEvents, mapPostgresWaitEvent(item, sampleLoc))
		}
		out.Truncated = out.Truncated || postgresHistoryTruncated(waitTotal, len(waitEvents), q.Limit)
		if err != nil {
			out.Truncated = true
		}
	}
	topSQL, topTotal, err := fetchHistoryPages(queryCtx, q.Limit, func(offset, limit int32) ([]rdsmodel.TopSql, int32, error) {
		return c.history.ListTopSQL(queryCtx, cred, q.ProjectID, q.Region, q.InstanceID, q.From*1000, q.To*1000, offset, limit)
	})
	if err != nil {
		reason := evidenceErrorReason(err, "rds history top sql query failed")
		out.CollectionErrors = append(out.CollectionErrors, "top_sql:"+reason)
		if len(topSQL) == 0 {
			out.MissingEvidence = appendPostgresMissing(out.MissingEvidence, "postgres_top_sql")
		}
	}
	if len(topSQL) > 0 {
		out.TopSQLTotalCount = topTotal
		for _, item := range topSQL {
			out.TopSQL = append(out.TopSQL, mapPostgresTopSQL(item, sampleLoc))
		}
		out.Truncated = out.Truncated || postgresHistoryTruncated(topTotal, len(topSQL), q.Limit)
		if err != nil {
			out.Truncated = true
		}
	}
	// 慢日志/错误日志是独立证据快照：任一查询失败只影响 db_log 自身状态，
	// 不回写 activity 的 missing_evidence/collection_errors，保持主现场证据语义稳定。
	out.DBLogEvidence = c.collectDBLogs(queryCtx, cred, snapshot.Provider, q)
	// 应用日志使用原始请求上下文而不是 queryCtx：RDS 内部预算只约束云上 PostgreSQL
	// 证据，应用日志由 ApplicationLogCollector 自己应用独立超时。
	out.ApplicationLogEvidence = c.collectApplicationLogs(ctx, userID, out, q)
	return out, nil
}

// collectApplicationLogs 采集同窗应用日志证据（厂商中立）。
// 服务候选从历史会话 application_name 提取；无候选时证据 skipped 并如实记录原因，
// 采集端口未配置时证据缺席（nil），由覆盖度评估统一表达。
func (c *PostgresCollector) collectApplicationLogs(queryCtx context.Context, userID string, out *aiapp.PostgresEvidenceResult, q aiapp.PostgresEvidenceQuery) *aiapp.ApplicationLogEvidenceResult {
	if c.appLogs == nil {
		return nil
	}
	sessionCandidates := deriveApplicationLogServiceCandidates(out)
	resolvedCandidates, candidateSources, candidateTrustLevels, resolutionLimitations := c.resolveApplicationLogServiceCandidates(queryCtx, userID, q)
	candidates, truncated := mergeApplicationLogCandidates(resolvedCandidates, sessionCandidates, applicationLogMaxCandidates)
	if truncated {
		resolutionLimitations = append(resolutionLimitations, "service_candidates_truncated")
	}
	for _, name := range sessionCandidates {
		if _, exists := candidateSources[name]; !exists {
			candidateSources[name] = "session_application_name"
		}
	}
	includedSources := make(map[string]string, len(candidates))
	for _, name := range candidates {
		if source, exists := candidateSources[name]; exists {
			includedSources[name] = source
		}
	}
	candidateSources = includedSources
	// 会话自报候选（session_application_name）没有 CMDB 边，按决策 1 属 T1 单源自报。
	includedTrust := make(map[string]string, len(candidates))
	for _, name := range candidates {
		if level, exists := candidateTrustLevels[name]; exists {
			includedTrust[name] = level
		} else {
			includedTrust[name] = "T1"
		}
	}
	if len(candidates) == 0 {
		return &aiapp.ApplicationLogEvidenceResult{
			Status:        aiapp.EvidenceStatusSkipped,
			SchemaVersion: aiapp.ApplicationLogEvidenceSchemaVersion,
			Reason:        "no service candidates from cmdb or history sessions",
			Limitations:   resolutionLimitations,
		}
	}
	result, err := c.appLogs.CollectApplicationLogs(queryCtx, userID, aiapp.ApplicationLogCollectQuery{
		ServiceCandidates:           candidates,
		ServiceCandidateSources:     candidateSources,
		ServiceCandidateTrustLevels: includedTrust,
		ResolutionLimitations:       resolutionLimitations,
		From:                        q.From, To: q.To,
	})
	if err != nil {
		return &aiapp.ApplicationLogEvidenceResult{
			Status:        aiapp.EvidenceStatusError,
			SchemaVersion: aiapp.ApplicationLogEvidenceSchemaVersion,
			Reason:        "application log collector failed",
		}
	}
	if result == nil {
		return nil
	}
	enrichApplicationLogMetadata(result, q)
	return result
}

// resolveApplicationLogServiceCandidates 通过 CMDB 云资源坐标查找依赖该 RDS 的业务应用。
// 返回候选保持 asset 层顺序（显式别名优先于应用名/资源名）；错误只转为 limitation，
// 因为应用日志证据不能因 CMDB 未登记/权限边界而丢失既有会话候选。
func (c *PostgresCollector) resolveApplicationLogServiceCandidates(ctx context.Context, userID string, q aiapp.PostgresEvidenceQuery) ([]string, map[string]string, map[string]string, []string) {
	sources := map[string]string{}
	trustLevels := map[string]string{}
	if c.serviceResolver == nil {
		return nil, sources, trustLevels, nil
	}
	resolved, err := c.serviceResolver.ResolveServiceCandidates(ctx, userID, aiapp.ApplicationLogServiceResolveQuery{
		CloudResourceID: q.InstanceID, AccountID: q.AccountID,
		Region: q.Region, CloudResourceType: "rds",
	})
	if err != nil {
		limitation := "cmdb_service_resolution_unavailable"
		if apperr.CodeOf(err) == apperr.CodePermissionDenied {
			limitation = "cmdb_service_resolution_denied"
		}
		return nil, sources, trustLevels, []string{limitation}
	}
	if resolved == nil {
		return nil, sources, trustLevels, nil
	}
	for name, source := range resolved.CandidateSources {
		sources[name] = source
	}
	for name, level := range resolved.CandidateTrustLevels {
		trustLevels[name] = level
	}
	return append([]string(nil), resolved.ServiceCandidates...), sources, trustLevels, append([]string(nil), resolved.Limitations...)
}

// mergeApplicationLogCandidates 将 CMDB 候选置于会话候选之前并精确去重；
// 不做大小写/模糊归一化，因为 SigNoz service.name 查询必须保持显式精确语义。
func mergeApplicationLogCandidates(first, second []string, limit int) ([]string, bool) {
	seen := map[string]bool{}
	out := make([]string, 0, len(first)+len(second))
	truncated := false
	for _, values := range [][]string{first, second} {
		for _, value := range values {
			value = strings.TrimSpace(value)
			if value == "" || seen[value] {
				continue
			}
			seen[value] = true
			if limit > 0 && len(out) >= limit {
				truncated = true
				continue
			}
			out = append(out, value)
		}
	}
	return out, truncated
}

// deriveApplicationLogServiceCandidates 从会话提取去重应用名候选。
// 保留原始大小写与顺序，不做臆造归一化；后端 service.name 匹配语义由采集端口处理。
func deriveApplicationLogServiceCandidates(out *aiapp.PostgresEvidenceResult) []string {
	if out == nil {
		return nil
	}
	seen := map[string]bool{}
	candidates := []string{}
	for _, session := range out.Sessions {
		name := strings.TrimSpace(session.AppName)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		candidates = append(candidates, name)
	}
	return candidates
}

// enrichApplicationLogMetadata 回填快照元数据；evidence_id 由 finalizer 统一分配。
func enrichApplicationLogMetadata(result *aiapp.ApplicationLogEvidenceResult, q aiapp.PostgresEvidenceQuery) {
	if result.SchemaVersion == "" {
		result.SchemaVersion = aiapp.ApplicationLogEvidenceSchemaVersion
	}
	if result.WindowStart == 0 {
		result.WindowStart = q.From
	}
	if result.WindowEnd == 0 {
		result.WindowEnd = q.To
	}
	if result.CollectedAt == 0 {
		result.CollectedAt = time.Now().Unix()
	}
	if result.ResourceID == "" {
		result.ResourceID = q.ResourceID
	}
	if result.OriginalCount == 0 {
		result.OriginalCount = len(result.Entries)
	}
	result.RetainedCount = len(result.Entries)
}

// collectDBLogs 采集同窗同实例的 RDS 慢日志与错误日志。两侧相互独立：
// 单侧失败只记入 db_log 证据的 missing_evidence/collection_errors；
// 两侧都失败时证据整体为 error（无任何可留证数据）。
func (c *PostgresCollector) collectDBLogs(queryCtx context.Context, cred huawei.AKSKCredential, provider string, q aiapp.PostgresEvidenceQuery) *aiapp.PostgresDBLogEvidenceResult {
	result := &aiapp.PostgresDBLogEvidenceResult{
		Status: aiapp.EvidenceStatusOK, Provider: provider,
		ProjectID: q.ProjectID, ResourceID: q.ResourceID, InstanceID: q.InstanceID,
		WindowStart: q.From, WindowEnd: q.To, CollectedAt: time.Now().Unix(),
		CollectionSource: "rds_slow_error_log_api",
	}
	if c.logs == nil {
		result.Status = aiapp.EvidenceStatusError
		result.Reason = "rds log client is not configured"
		result.MissingEvidence = []string{"postgres_slow_log", "postgres_error_log"}
		return result
	}
	slowLogs, slowTotal, slowErr := fetchDBLogPages(queryCtx, postgresDBLogMaxRows, func(offset, limit int64) ([]rdsmodel.SlowLog, int32, error) {
		return c.logs.ListSlowLogs(queryCtx, cred, q.ProjectID, q.Region, q.InstanceID, q.From*1000, q.To*1000, offset, limit)
	})
	if slowErr != nil {
		reason := evidenceErrorReason(slowErr, "rds slow log query failed")
		if errors.Is(queryCtx.Err(), context.DeadlineExceeded) {
			reason = "rds slow log query timeout"
		}
		result.MissingEvidence = appendPostgresMissing(result.MissingEvidence, "postgres_slow_log")
		result.CollectionErrors = append(result.CollectionErrors, "slow_log:"+reason)
	} else {
		result.SlowLogTotalCount = slowTotal
		for _, item := range slowLogs {
			result.SlowLogs = append(result.SlowLogs, mapPostgresSlowLogEntry(item))
		}
		result.Truncated = result.Truncated || postgresDBLogTruncated(slowTotal, len(slowLogs))
	}
	errorLogs, errorTotal, errorErr := fetchDBLogPages(queryCtx, postgresDBLogMaxRows, func(offset, limit int64) ([]rdsmodel.ErrorLog, int32, error) {
		return c.logs.ListErrorLogs(queryCtx, cred, q.ProjectID, q.Region, q.InstanceID, q.From*1000, q.To*1000, offset, limit)
	})
	if errorErr != nil {
		reason := evidenceErrorReason(errorErr, "rds error log query failed")
		if errors.Is(queryCtx.Err(), context.DeadlineExceeded) {
			reason = "rds error log query timeout"
		}
		result.MissingEvidence = appendPostgresMissing(result.MissingEvidence, "postgres_error_log")
		result.CollectionErrors = append(result.CollectionErrors, "error_log:"+reason)
	} else {
		result.ErrorLogTotalCount = errorTotal
		skipped := 0
		for _, item := range errorLogs {
			// RDS 把多行事件的续行拆成独立条目：level=STATEMENT 的条目 content
			// 即未脱敏 SQL 原文，level=HINT 无诊断价值，一律不进证据。
			if postgresErrorLogEntrySkippable(item.Level) {
				skipped++
				continue
			}
			result.ErrorLogs = append(result.ErrorLogs, mapPostgresErrorLogEntry(item))
		}
		if skipped > 0 {
			result.Limitations = append(result.Limitations, fmt.Sprintf("statement_hint_entries_skipped=%d", skipped))
		}
		result.Truncated = result.Truncated || postgresDBLogTruncated(errorTotal, len(errorLogs))
	}
	if slowErr != nil && errorErr != nil {
		result.Status = aiapp.EvidenceStatusError
		result.Reason = "rds slow log and error log queries both failed"
		return result
	}
	return result
}

func postgresDBLogTruncated(total int32, fetched int) bool {
	if total > int32(fetched) {
		return true
	}
	return total < 0 && fetched >= postgresDBLogMaxRows
}

// fetchDBLogPages 慢/错误日志分页拉取：日志 API 的 offset 是 int64 行偏移，
// 与历史会话分页语义一致但类型不同，因此独立实现。
func fetchDBLogPages[T any](ctx context.Context, maxRows int, fetch func(offset, limit int64) ([]T, int32, error)) ([]T, int32, error) {
	if maxRows <= 0 || maxRows > postgresDBLogMaxRows {
		maxRows = postgresDBLogMaxRows
	}
	out := make([]T, 0, maxRows)
	var total int32
	for offset := 0; offset < maxRows; {
		if err := ctx.Err(); err != nil {
			return out, total, err
		}
		limit := int64(postgresDBLogPageLimit)
		if remaining := maxRows - offset; remaining < int(limit) {
			limit = int64(remaining)
		}
		rows, rowTotal, err := fetch(int64(offset), limit)
		if err != nil {
			return nil, total, err
		}
		total = rowTotal
		out = append(out, rows...)
		if len(rows) < int(limit) || (total > 0 && len(out) >= int(total)) {
			break
		}
		offset += len(rows)
		if len(rows) == 0 {
			break
		}
	}
	return out, total, nil
}

func normalizePostgresEvidenceQuery(q aiapp.PostgresEvidenceQuery, rowLimit int) aiapp.PostgresEvidenceQuery {
	q.AccountID = strings.TrimSpace(q.AccountID)
	q.Region = strings.TrimSpace(q.Region)
	q.ProjectID = strings.TrimSpace(q.ProjectID)
	q.InstanceID = strings.TrimSpace(q.InstanceID)
	q.ResourceID = strings.TrimSpace(q.ResourceID)
	if rowLimit <= 0 {
		rowLimit = defaultPostgresHistoryRowLimit
	}
	if q.Limit <= 0 || q.Limit > rowLimit {
		q.Limit = rowLimit
	}
	return q
}

func validatePostgresEvidenceQuery(q aiapp.PostgresEvidenceQuery) string {
	switch {
	case q.AccountID == "":
		return "no_account"
	case q.Region == "":
		return "no_region"
	case !postgresInstanceIDPattern.MatchString(q.InstanceID):
		return "invalid_rds_instance_id"
	case q.From <= 0 || q.To <= 0 || q.From >= q.To:
		return "invalid_time_range"
	case q.To-q.From > postgresHistoryMaxWindow:
		return "time range exceeds 7 days"
	default:
		return ""
	}
}

func resolvePostgresProjectID(snapshot *obsdomain.AccountSnapshot, q aiapp.PostgresEvidenceQuery) string {
	if q.ProjectID != "" {
		return q.ProjectID
	}
	cfg := obsapp.ParseSyncModeConfig(snapshot.ExtraConfig)
	return strings.TrimSpace(cfg.ResolveProjectID(q.Region, strings.TrimSpace(snapshot.ProjectID)))
}

func degradedPostgresEvidence(status, reason string, q aiapp.PostgresEvidenceQuery) *aiapp.PostgresEvidenceResult {
	return &aiapp.PostgresEvidenceResult{
		Status: status, Reason: reason, ProjectID: q.ProjectID, ResourceID: q.ResourceID,
		InstanceID: q.InstanceID, WindowStart: q.From, WindowEnd: q.To, CollectedAt: time.Now().Unix(),
		PullLimit:       q.Limit,
		MissingEvidence: []string{"postgres_activity", "postgres_lock", "postgres_wait_events", "postgres_top_sql"},
	}
}

func postgresStatusForError(err error) string {
	reason := strings.ToLower(err.Error())
	if strings.Contains(reason, "permission denied") {
		return aiapp.EvidenceStatusPermissionDenied
	}
	return aiapp.EvidenceStatusError
}

func appendPostgresMissing(existing []string, missing string) []string {
	for _, item := range existing {
		if item == missing {
			return existing
		}
	}
	return append(existing, missing)
}

func postgresHistoryTruncated(total int32, fetched, maxRows int) bool {
	if total > int32(fetched) {
		return true
	}
	return total < 0 && maxRows > 0 && fetched >= maxRows
}

func fetchHistoryPages[T any](ctx context.Context, maxRows int, fetch func(offset, limit int32) ([]T, int32, error)) ([]T, int32, error) {
	if maxRows <= 0 {
		maxRows = defaultPostgresHistoryRowLimit
	}
	out := make([]T, 0, maxRows)
	var total int32
	for offset := 0; offset < maxRows; {
		if err := ctx.Err(); err != nil {
			return out, total, err
		}
		limit := int32(postgresHistoryPageLimit)
		if remaining := maxRows - offset; remaining < int(limit) {
			limit = int32(remaining)
		}
		rows, rowTotal, err := fetch(int32(offset), limit)
		if err != nil {
			return out, total, err
		}
		total = rowTotal
		out = append(out, rows...)
		if len(rows) < int(limit) || (total > 0 && len(out) >= int(total)) {
			break
		}
		offset += len(rows)
		if len(rows) == 0 {
			break
		}
	}
	return out, total, nil
}

// matchSessionResources 决策 4 内存阶段关联：用完整客户端 IP 精确匹配同账号私网 IP。
// 完整 IP 只在本函数内存生命周期使用，绝不写入证据/日志；匹配结果只携带资源业务 ID。
func (c *PostgresCollector) matchSessionResources(ctx context.Context, userID string, q aiapp.PostgresEvidenceQuery, sessions []rdsmodel.Session) []aiapp.SessionResourceMatch {
	if c.ipMatcher == nil || len(sessions) == 0 {
		return nil
	}
	type hit struct {
		resourceName string
		count        int
	}
	// ipToResource 是完整 IP 到资源业务 ID 的内存映射，随函数返回即销毁，绝不持久化。
	ipToResource := map[string]string{}
	resourceNames := map[string]string{}
	queried := map[string]bool{}
	for _, item := range sessions {
		ip := strings.TrimSpace(stringValue(item.ClientIpAddress))
		if ip == "" || queried[ip] {
			continue
		}
		queried[ip] = true
		match, err := c.ipMatcher.MatchResourceByPrivateIP(ctx, userID, aiapp.SessionResourceIPMatchQuery{
			AccountID: q.AccountID, Region: q.Region, PrivateIP: ip,
		})
		if err != nil || match == nil || match.Ambiguous || match.ResourceID == "" {
			continue
		}
		ipToResource[ip] = match.ResourceID
		resourceNames[match.ResourceID] = match.ResourceName
	}
	if len(ipToResource) == 0 {
		return nil
	}
	matched := map[string]*hit{}
	for _, item := range sessions {
		ip := strings.TrimSpace(stringValue(item.ClientIpAddress))
		resourceID, ok := ipToResource[ip]
		if !ok {
			continue
		}
		if _, exists := matched[resourceID]; !exists {
			matched[resourceID] = &hit{resourceName: resourceNames[resourceID]}
		}
		matched[resourceID].count++
	}
	out := make([]aiapp.SessionResourceMatch, 0, len(matched))
	now := time.Now().Unix()
	for resourceID, h := range matched {
		out = append(out, aiapp.SessionResourceMatch{
			ResourceID: resourceID, ResourceName: h.resourceName,
			MatchMethod: "private_ip_exact", MatchedAt: now, SessionCount: h.count,
		})
	}
	return out
}
