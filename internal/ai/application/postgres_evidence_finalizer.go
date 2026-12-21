package application

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"time"

	aievidence "github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/pkg/logger"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/google/uuid"
)

func finalizePostgresEvidence(ctx context.Context, store PostgresEvidenceStore, query PostgresEvidenceQuery, result *PostgresEvidenceResult, maxBytes int) *PostgresEvidenceResult {
	return finalizePostgresEvidenceWithMetric(ctx, store, query, result, maxBytes, nil)
}

// finalizePostgresEvidenceWithMetric 定稿 PostgreSQL 现场。P0-2 起 activity payload
// 使用 ai.postgres_activity.v2：原始采样行先按 pid 聚合成生命周期，Top SQL 与等待事件
// 拆成维度独立快照；字节裁剪不再串行清空某个维度。
func finalizePostgresEvidenceWithMetric(ctx context.Context, store PostgresEvidenceStore, query PostgresEvidenceQuery, result *PostgresEvidenceResult, maxBytes int, metricEvidence *MetricEvidenceResult) *PostgresEvidenceResult {
	evidence := clonePostgresEvidence(result)
	if evidence == nil {
		evidence = &PostgresEvidenceResult{Status: EvidenceStatusError, Reason: "empty postgres evidence result"}
	}
	if evidence.Status == "" {
		evidence.Status = EvidenceStatusOK
	}
	preparePostgresEvidenceMetadata(ctx, evidence, query)
	rawSessions := append([]PostgresSession(nil), evidence.Sessions...)
	evidence.SourceSessionSampleCount = len(rawSessions)
	evidence.OriginalCount = len(rawSessions)
	evidence.RetainedCount = evidence.OriginalCount
	if evidence.PullLimit == 0 && query.Limit > 0 {
		evidence.PullLimit = query.Limit
	}
	if start, end, ok := aievidence.PostgresSessionSampleTimeRange(rawSessions); ok {
		evidence.CoveredWindowStart = start
		evidence.CoveredWindowEnd = end
	}
	hadLockSignal := postgresHasLockSignal(rawSessions)
	evidence.HasLockWaitSignal = hadLockSignal
	var lockSource *PostgresEvidenceResult
	if evidence.Status != EvidenceStatusOK {
		clearPostgresEvidenceRecords(evidence)
		evidence.MissingEvidence = appendMissingEvidence(evidence.MissingEvidence, "postgres_activity")
		evidence.MissingEvidence = appendMissingEvidence(evidence.MissingEvidence, "postgres_lock")
	} else {
		if hadLockSignal {
			// 先把 lock 缺口并入 activity missing_evidence，再裁剪 activity，
			// 保证落库 payload 的缺失清单与限额裁剪结果一致。
			if provisional := derivePostgresLockEvidence(evidence); provisional != nil {
				for _, missing := range provisional.MissingEvidence {
					evidence.MissingEvidence = appendMissingEvidence(evidence.MissingEvidence, missing)
				}
			}
			lockSource = clonePostgresEvidence(evidence)
		}
		rounds := postgresSessionRounds(evidence, metricEvidence)
		lifecycles, rounds := aievidence.BuildPostgresSessionLifecycles(rawSessions, rounds)
		evidence.SessionLifecycles = lifecycles
		evidence.SessionRounds = rounds
		evidence.OriginalCount = len(lifecycles)
		evidence.RetainedCount = len(lifecycles)
		evidence.TopSQLEvidence = buildPostgresTopSQLEvidence(evidence)
		evidence.WaitEventEvidence = buildPostgresWaitEventEvidence(evidence)
		// v2 payload 不再嵌入原始采样行或维度明细；它们分别由生命周期与独立快照承载。
		evidence.Sessions = nil
		evidence.WaitEvents = nil
		evidence.TopSQL = nil
	}
	// 维度快照在 activity 字节裁剪与落库前定稿：若维度自身编码/持久化失败，activity 的
	// missing_evidence 能如实记录该缺口。维度失败是部分失败，不让主会话证据整体失败。
	if evidence.Status == EvidenceStatusOK {
		if evidence.TopSQLEvidence != nil {
			evidence.TopSQLEvidence = finalizePostgresTopSQLEvidence(ctx, store, query, evidence.TopSQLEvidence, evidence.EvidenceID, maxBytes)
			if evidence.TopSQLEvidence == nil || evidence.TopSQLEvidence.Status != EvidenceStatusOK || evidence.TopSQLEvidence.EvidenceID == "" {
				evidence.MissingEvidence = appendMissingEvidence(evidence.MissingEvidence, "postgres_top_sql")
			}
		}
		if evidence.WaitEventEvidence != nil {
			evidence.WaitEventEvidence = finalizePostgresWaitEventEvidence(ctx, store, query, evidence.WaitEventEvidence, evidence.EvidenceID, maxBytes)
			if evidence.WaitEventEvidence == nil || evidence.WaitEventEvidence.Status != EvidenceStatusOK || evidence.WaitEventEvidence.EvidenceID == "" {
				evidence.MissingEvidence = appendMissingEvidence(evidence.MissingEvidence, "postgres_wait_events")
			}
		}
	}
	capped, err := capPostgresEvidenceBytes(evidence, maxBytes)
	if err != nil {
		return postgresEvidenceFailure(evidence, "postgres_snapshot_encode_failed")
	}
	evidence = capped
	if evidence.Status == EvidenceStatusOK && lockSource != nil {
		// lock 是独立证据快照：即使 activity 为限额裁剪了生命周期，锁边仍从
		// 裁剪前已脱敏会话派生，并以 source_activity_truncated limitation 明示；
		// 锁边自身携带 blocked/blocking 摘要，不依赖 activity payload 中的数组下标。
		lockSource.Truncated = postgresActivitySourceTruncated(evidence, len(rawSessions))
		lockEvidence, lockErr := capPostgresLockEvidenceBytes(derivePostgresLockEvidence(lockSource), maxBytes)
		if lockErr != nil {
			evidence.MissingEvidence = appendMissingEvidence(evidence.MissingEvidence, "postgres_lock")
			return postgresEvidenceFailure(evidence, "postgres_lock_snapshot_encode_failed")
		}
		evidence.LockEvidence = lockEvidence
	}
	if store == nil {
		if evidence.Status == EvidenceStatusOK {
			return postgresEvidenceFailure(evidence, "postgres_snapshot_store_disabled")
		}
		clearPostgresEvidenceID(evidence)
		return evidence
	}
	if err := store.SavePostgres(ctx, query, evidence); err != nil {
		logger.From(ctx).Warn("postgres evidence snapshot persist failed",
			logger.String("evidence_id", evidence.EvidenceID), logger.String("status", evidence.Status), logger.Error(err))
		if evidence.Status == EvidenceStatusOK {
			return postgresEvidenceFailure(evidence, "postgres_snapshot_persist_failed")
		}
		clearPostgresEvidenceID(evidence)
		return evidence
	}
	if evidence.LockEvidence != nil {
		if err := store.SavePostgresLock(ctx, query, evidence.LockEvidence); err != nil {
			logger.From(ctx).Warn("postgres lock evidence snapshot persist failed",
				logger.String("evidence_id", evidence.LockEvidence.EvidenceID), logger.String("status", evidence.LockEvidence.Status), logger.Error(err))
			if evidence.Status == EvidenceStatusOK {
				evidence.MissingEvidence = appendMissingEvidence(evidence.MissingEvidence, "postgres_lock")
				return postgresEvidenceFailure(evidence, "postgres_lock_snapshot_persist_failed")
			}
		}
	}
	if evidence.DBLogEvidence != nil {
		if evidence.Status == EvidenceStatusOK {
			// db log 是可选证据：独立定稿落库，持久化失败只让 db_log 自身转为
			// error 并清空条目，不把未持久化数据交给模型，也不让 activity 整体失败。
			evidence.DBLogEvidence = attachPostgresSessionEndEvents(evidence.DBLogEvidence, evidence.SessionLifecycles)
			evidence.DBLogEvidence = finalizePostgresDBLogEvidence(ctx, store, query, evidence.DBLogEvidence, maxBytes)
		} else {
			evidence.DBLogEvidence = nil
		}
	}
	if evidence.WorkloadResolutionEvidence != nil {
		if evidence.Status == EvidenceStatusOK {
			// 身份解析与 db log 同一可选证据语义：独立定稿、fail-closed，失败只让自身转 error。
			evidence.WorkloadResolutionEvidence = finalizeWorkloadResolutionEvidence(ctx, store, query, evidence.WorkloadResolutionEvidence, evidence.EvidenceID, maxBytes)
		} else {
			evidence.WorkloadResolutionEvidence = nil
		}
	}
	if evidence.ApplicationLogEvidence != nil {
		if evidence.Status == EvidenceStatusOK {
			// application log 与 db log 同一可选证据语义。
			evidence.ApplicationLogEvidence = finalizeApplicationLogEvidence(ctx, store, query, evidence.ApplicationLogEvidence, maxBytes)
		} else {
			evidence.ApplicationLogEvidence = nil
		}
	}
	if evidence.TraceEvidence != nil {
		if evidence.Status == EvidenceStatusOK {
			// trace 与 workload_resolution 同一可选证据语义：独立定稿、fail-closed，失败只让自身转 error。
			evidence.TraceEvidence = finalizeTraceEvidence(ctx, store, query, evidence.TraceEvidence, evidence.EvidenceID, maxBytes)
		} else {
			evidence.TraceEvidence = nil
		}
	}
	if evidence.K8sWorkloadEventsEvidence != nil {
		if evidence.Status == EvidenceStatusOK {
			// k8s_workload_events 与 trace 同一可选证据语义：独立定稿、fail-closed，失败只让自身转 error。
			evidence.K8sWorkloadEventsEvidence = finalizeK8sWorkloadEventsEvidence(ctx, store, query, evidence.K8sWorkloadEventsEvidence, evidence.EvidenceID, maxBytes)
		} else {
			evidence.K8sWorkloadEventsEvidence = nil
		}
	}
	return evidence
}

// finalizeApplicationLogEvidence 定稿应用日志证据：补齐元数据、裁剪并 fail-closed 落库。
// 与 db log 同一可选证据语义：只有 ok 且持久化成功的证据才携带 entries 与 evidence_id 进入诊断；
// 持久化失败转为 error 并清空条目，不把未落库数据交给模型。非 ok 结果不分配证据 ID，
// 避免审计/补采响应出现无法回放的悬空锚点。
func finalizeApplicationLogEvidence(ctx context.Context, store PostgresEvidenceStore, query PostgresEvidenceQuery, evidence *ApplicationLogEvidenceResult, maxBytes int) *ApplicationLogEvidenceResult {
	if evidence == nil {
		return nil
	}
	if evidence.SchemaVersion == "" {
		evidence.SchemaVersion = ApplicationLogEvidenceSchemaVersion
	}
	if evidence.TraceID == "" {
		evidence.TraceID = httpx.TraceIDFromCtx(ctx)
	}
	if evidence.ResourceID == "" {
		evidence.ResourceID = query.ResourceID
	}
	if evidence.WindowStart == 0 {
		evidence.WindowStart = query.From
	}
	if evidence.WindowEnd == 0 {
		evidence.WindowEnd = query.To
	}
	if evidence.CollectedAt == 0 {
		evidence.CollectedAt = time.Now().Unix()
	}
	if evidence.Status != EvidenceStatusOK {
		evidence.Entries = nil
		evidence.RetainedCount = 0
		evidence.EvidenceID = ""
		return evidence
	}
	if evidence.EvidenceID == "" {
		evidence.EvidenceID = "ev-" + uuid.NewString()
	}
	evidence.OriginalCount = len(evidence.Entries)
	evidence.RetainedCount = evidence.OriginalCount
	capped, err := capApplicationLogEvidenceBytes(evidence, maxBytes)
	if err != nil {
		return failApplicationLogEvidence(evidence, "application_log_snapshot_encode_failed")
	}
	evidence = capped
	if store == nil {
		return failApplicationLogEvidence(evidence, "application_log_snapshot_store_disabled")
	}
	if err := store.SaveApplicationLog(ctx, query, evidence); err != nil {
		logger.From(ctx).Warn("application log evidence snapshot persist failed",
			logger.String("evidence_id", evidence.EvidenceID), logger.Error(err))
		return failApplicationLogEvidence(evidence, "application_log_snapshot_persist_failed")
	}
	return evidence
}

// capApplicationLogEvidenceBytes 按统一快照字节预算从尾部裁剪条目。
// 计数与 truncated 标记保留；事实 pointer 始终以裁剪后 entries 下标为准。
func capApplicationLogEvidenceBytes(evidence *ApplicationLogEvidenceResult, maxBytes int) (*ApplicationLogEvidenceResult, error) {
	if evidence == nil {
		return nil, nil
	}
	if maxBytes <= 0 {
		maxBytes = maxEvidencePayloadBytes
	}
	raw, err := json.Marshal(evidence)
	if err != nil {
		return nil, err
	}
	if len(raw) <= maxBytes {
		return evidence, nil
	}
	trimmed := cloneApplicationLogEvidence(evidence)
	trimmed.Truncated = true
	trimmed.Reason = "truncated"
	for {
		raw, err = json.Marshal(trimmed)
		if err != nil {
			return nil, err
		}
		if len(raw) <= maxBytes {
			trimmed.RetainedCount = len(trimmed.Entries)
			return trimmed, nil
		}
		if len(trimmed.Entries) == 0 {
			return nil, errors.New("application log evidence metadata exceeds payload limit")
		}
		trimmed.Entries = trimmed.Entries[:len(trimmed.Entries)-1]
	}
}

func failApplicationLogEvidence(evidence *ApplicationLogEvidenceResult, reason string) *ApplicationLogEvidenceResult {
	evidence.Status = EvidenceStatusError
	evidence.Reason = reason
	evidence.Entries = nil
	evidence.RetainedCount = 0
	evidence.EvidenceID = ""
	return evidence
}

func preparePostgresEvidenceMetadata(ctx context.Context, evidence *PostgresEvidenceResult, query PostgresEvidenceQuery) {
	evidence.SchemaVersion = PostgresEvidenceSchemaV2
	evidence.EvidenceID = strings.TrimSpace(evidence.EvidenceID)
	if evidence.EvidenceID == "" {
		evidence.EvidenceID = "ev-" + uuid.NewString()
	}
	if evidence.TraceID == "" {
		evidence.TraceID = httpx.TraceIDFromCtx(ctx)
	}
	if evidence.ProjectID == "" {
		evidence.ProjectID = query.ProjectID
	}
	if evidence.ResourceID == "" {
		evidence.ResourceID = query.ResourceID
	}
	if evidence.InstanceID == "" {
		evidence.InstanceID = query.InstanceID
	}
	if evidence.WindowStart == 0 {
		evidence.WindowStart = query.From
	}
	if evidence.WindowEnd == 0 {
		evidence.WindowEnd = query.To
	}
	if evidence.CollectedAt == 0 {
		evidence.CollectedAt = time.Now().Unix()
	}
}

func clonePostgresEvidence(evidence *PostgresEvidenceResult) *PostgresEvidenceResult {
	if evidence == nil {
		return nil
	}
	out := *evidence
	out.Sessions = append([]PostgresSession(nil), evidence.Sessions...)
	out.WaitEvents = append([]PostgresWaitEvent(nil), evidence.WaitEvents...)
	out.TopSQL = append([]PostgresTopSQL(nil), evidence.TopSQL...)
	out.SessionResourceMatches = append([]SessionResourceMatch(nil), evidence.SessionResourceMatches...)
	out.SessionLifecycles = clonePostgresSessionLifecycles(evidence.SessionLifecycles)
	out.SessionRounds = append([]PostgresSessionRound(nil), evidence.SessionRounds...)
	out.MissingEvidence = append([]string(nil), evidence.MissingEvidence...)
	out.CollectionErrors = append([]string(nil), evidence.CollectionErrors...)
	out.Limitations = append([]string(nil), evidence.Limitations...)
	out.TopSQLEvidence = clonePostgresTopSQLEvidence(evidence.TopSQLEvidence)
	out.WaitEventEvidence = clonePostgresWaitEventEvidence(evidence.WaitEventEvidence)
	out.LockEvidence = clonePostgresLockEvidence(evidence.LockEvidence)
	out.DBLogEvidence = clonePostgresDBLogEvidence(evidence.DBLogEvidence)
	out.WorkloadResolutionEvidence = cloneWorkloadResolutionEvidence(evidence.WorkloadResolutionEvidence)
	out.ApplicationLogEvidence = cloneApplicationLogEvidence(evidence.ApplicationLogEvidence)
	out.TraceEvidence = cloneTraceEvidence(evidence.TraceEvidence)
	out.K8sWorkloadEventsEvidence = cloneK8sWorkloadEventsEvidence(evidence.K8sWorkloadEventsEvidence)
	return &out
}

func clonePostgresSessionLifecycles(lifecycles []PostgresSessionLifecycle) []PostgresSessionLifecycle {
	out := make([]PostgresSessionLifecycle, len(lifecycles))
	for i, lifecycle := range lifecycles {
		out[i] = lifecycle
		out[i].TransactionStartTimes = append([]string(nil), lifecycle.TransactionStartTimes...)
		out[i].QueryStartTimes = append([]string(nil), lifecycle.QueryStartTimes...)
		out[i].StateChangeTimes = append([]string(nil), lifecycle.StateChangeTimes...)
		out[i].QueryIDs = append([]string(nil), lifecycle.QueryIDs...)
		out[i].SQLSummaries = append([]string(nil), lifecycle.SQLSummaries...)
		out[i].StateTransitions = append([]PostgresSessionStateTransition(nil), lifecycle.StateTransitions...)
		out[i].RoundIDs = append([]string(nil), lifecycle.RoundIDs...)
	}
	return out
}

func cloneApplicationLogEvidence(evidence *ApplicationLogEvidenceResult) *ApplicationLogEvidenceResult {
	if evidence == nil {
		return nil
	}
	out := *evidence
	out.Entries = append([]ApplicationLogEntry(nil), evidence.Entries...)
	out.Limitations = append([]string(nil), evidence.Limitations...)
	out.CollectionErrors = append([]string(nil), evidence.CollectionErrors...)
	if evidence.Query != nil {
		q := *evidence.Query
		q.ServiceCandidates = append([]string(nil), evidence.Query.ServiceCandidates...)
		q.MatchedServices = append([]string(nil), evidence.Query.MatchedServices...)
		out.Query = &q
	}
	return &out
}

type postgresTopSQLAggregate struct {
	item      PostgresTopSQL
	weight    int64
	firstSeen int
}

// aggregatePostgresTopSQL 将同一 SQL 的多个历史采样点聚合为一行。
// 分组键优先使用脱敏 SQL hash，其次 Query ID，最后退化为操作+摘要；
// Count 求和用于 Top N 排序，代表行保留最近采样时间及可读的脱敏摘要。
func aggregatePostgresTopSQL(rows []PostgresTopSQL, limit int) []PostgresTopSQL {
	if len(rows) == 0 || limit <= 0 {
		return nil
	}
	groups := map[string]*postgresTopSQLAggregate{}
	for i, row := range rows {
		key := strings.TrimSpace(row.SQLHash)
		if key == "" {
			key = "query:" + strings.TrimSpace(row.QueryID)
		} else {
			key = "hash:" + key
		}
		if key == "query:" {
			key = "sql:" + strings.TrimSpace(row.SQLOperation) + "\x00" + strings.TrimSpace(row.SQLSummary)
		}
		weight := int64(row.Count)
		if weight <= 0 {
			weight = 1
		}
		group, ok := groups[key]
		if !ok {
			groups[key] = &postgresTopSQLAggregate{item: row, weight: weight, firstSeen: i}
			continue
		}
		group.weight += weight
		group.item = mergePostgresTopSQLRepresentative(group.item, row)
	}
	ordered := make([]postgresTopSQLAggregate, 0, len(groups))
	for _, group := range groups {
		ordered = append(ordered, *group)
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].weight != ordered[j].weight {
			return ordered[i].weight > ordered[j].weight
		}
		return ordered[i].firstSeen < ordered[j].firstSeen
	})
	if len(ordered) > limit {
		ordered = ordered[:limit]
	}
	out := make([]PostgresTopSQL, 0, len(ordered))
	for _, group := range ordered {
		item := group.item
		if group.weight > int64(math.MaxInt32) {
			item.Count = math.MaxInt32
		} else {
			item.Count = int32(group.weight)
		}
		out = append(out, item)
	}
	return out
}

func mergePostgresTopSQLRepresentative(current, candidate PostgresTopSQL) PostgresTopSQL {
	if postgresTextTimeAfter(candidate.SampleTime, current.SampleTime) {
		current.SampleTime = candidate.SampleTime
	}
	if current.DatabaseName == "" {
		current.DatabaseName = candidate.DatabaseName
	}
	if current.UserHash == "" {
		current.UserHash = candidate.UserHash
	}
	if current.QueryID == "" {
		current.QueryID = candidate.QueryID
	}
	if current.SQLHash == "" {
		current.SQLHash = candidate.SQLHash
	}
	if current.SQLOperation == "" {
		current.SQLOperation = candidate.SQLOperation
	}
	if current.SQLSummary == "" {
		current.SQLSummary = candidate.SQLSummary
	}
	return current
}

func postgresTextTimeAfter(candidate, current string) bool {
	if candidate == current {
		return false
	}
	candidateTS, candidateOK := aievidence.ParsePostgresSampleTimeUnix(candidate)
	currentTS, currentOK := aievidence.ParsePostgresSampleTimeUnix(current)
	if candidateOK && currentOK {
		return candidateTS > currentTS
	}
	if candidateOK != currentOK {
		return candidateOK
	}
	return candidate > current
}

// postgresActivitySourceTruncated 判断 lock 的源会话证据是否不完整。
// activity.Truncated 是 session/wait_events/top_sql 上游拉取与平台字节裁剪的合并标记；
// lock 只能把“会话本身缺失”或“activity payload 因字节预算丢掉生命周期细节”记为
// source_activity_truncated，不能因为 Top SQL/等待事件维度截断而误标会话源不完整。
func postgresActivitySourceTruncated(evidence *PostgresEvidenceResult, sourceSamples int) bool {
	if evidence == nil {
		return false
	}
	if postgresDimensionPullTruncated(evidence.SessionTotalCount, sourceSamples, evidence.PullLimit) ||
		postgresDimensionCollectionFailed(evidence.CollectionErrors, "sessions:") {
		return true
	}
	if evidence.RetainedCount < evidence.OriginalCount {
		return true
	}
	for _, lifecycle := range evidence.SessionLifecycles {
		if lifecycle.DetailsTruncated {
			return true
		}
	}
	return false
}

func postgresEvidenceFailure(evidence *PostgresEvidenceResult, reason string) *PostgresEvidenceResult {
	evidence.Status = EvidenceStatusError
	evidence.Reason = reason
	clearPostgresEvidenceRecords(evidence)
	clearPostgresEvidenceID(evidence)
	return evidence
}

func clearPostgresEvidenceRecords(evidence *PostgresEvidenceResult) {
	evidence.Sessions = nil
	evidence.WaitEvents = nil
	evidence.TopSQL = nil
	evidence.SessionLifecycles = nil
	evidence.SessionRounds = nil
	evidence.SourceSessionSampleCount = 0
	evidence.HasLockWaitSignal = false
	evidence.TopSQLEvidence = nil
	evidence.WaitEventEvidence = nil
	evidence.LockEvidence = nil
	evidence.DBLogEvidence = nil
	evidence.WorkloadResolutionEvidence = nil
	evidence.ApplicationLogEvidence = nil
	evidence.TraceEvidence = nil
	evidence.K8sWorkloadEventsEvidence = nil
	evidence.RetainedCount = 0
}

func clearPostgresEvidenceID(evidence *PostgresEvidenceResult) {
	evidence.EvidenceID = ""
}

func postgresHasLockSignal(sessions []PostgresSession) bool {
	for _, session := range sessions {
		if postgresSessionHasLockWait(session) {
			return true
		}
	}
	return false
}

func postgresSessionHasLockWait(session PostgresSession) bool {
	return aievidence.PostgresSessionHasLockWait(session)
}

func postgresHasBlockedProcess(value string) bool {
	return aievidence.PostgresHasBlockedProcess(value)
}

func appendMissingEvidence(existing []string, missing string) []string {
	for _, item := range existing {
		if item == missing {
			return existing
		}
	}
	return append(existing, missing)
}
