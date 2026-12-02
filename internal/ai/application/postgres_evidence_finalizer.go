package application

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/734965549/aiops/pkg/logger"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/google/uuid"
)

// postgresTopSQLAggregatedLimit 是快照超限裁剪时保留的按 SQL 聚合 Top N。
// 超限只丢弃明细采样点，不能把整段 Top SQL 证据清空；只有连聚合行都超预算时才继续缩减。
const postgresTopSQLAggregatedLimit = 10

func finalizePostgresEvidence(ctx context.Context, store PostgresEvidenceStore, query PostgresEvidenceQuery, result *PostgresEvidenceResult, maxBytes int) *PostgresEvidenceResult {
	evidence := clonePostgresEvidence(result)
	if evidence == nil {
		evidence = &PostgresEvidenceResult{Status: EvidenceStatusError, Reason: "empty postgres evidence result"}
	}
	if evidence.Status == "" {
		evidence.Status = EvidenceStatusOK
	}
	preparePostgresEvidenceMetadata(ctx, evidence, query)
	evidence.OriginalCount = postgresRecordCount(evidence)
	evidence.RetainedCount = evidence.OriginalCount
	hadLockSignal := postgresHasLockSignal(evidence.Sessions)
	var lockSource *PostgresEvidenceResult
	if evidence.Status != EvidenceStatusOK {
		evidence.Sessions = nil
		evidence.WaitEvents = nil
		evidence.TopSQL = nil
		evidence.LockEvidence = nil
		evidence.DBLogEvidence = nil
		evidence.RetainedCount = 0
		evidence.MissingEvidence = appendMissingEvidence(evidence.MissingEvidence, "postgres_activity")
		evidence.MissingEvidence = appendMissingEvidence(evidence.MissingEvidence, "postgres_lock")
	} else {
		sort.SliceStable(evidence.Sessions, func(i, j int) bool {
			left, right := evidence.Sessions[i], evidence.Sessions[j]
			if postgresSessionHasLockWait(left) != postgresSessionHasLockWait(right) {
				return postgresSessionHasLockWait(left)
			}
			if left.TransactionExecutionTime != right.TransactionExecutionTime {
				return left.TransactionExecutionTime > right.TransactionExecutionTime
			}
			if left.SampleTime != right.SampleTime {
				return left.SampleTime > right.SampleTime
			}
			return left.SessionID < right.SessionID
		})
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
	}
	capped, err := capPostgresEvidenceBytes(evidence, maxBytes)
	if err != nil {
		return postgresEvidenceFailure(evidence, "postgres_snapshot_encode_failed")
	}
	evidence = capped
	if evidence.Status == EvidenceStatusOK && lockSource != nil {
		// lock 是独立证据快照：即使 activity 为限额裁剪了会话数组，锁边仍从
		// 裁剪前已脱敏会话派生，并以 source_activity_truncated limitation 明示；
		// 锁边自身携带 blocked/blocking 摘要，不依赖 activity payload 中的数组下标。
		lockSource.Truncated = evidence.Truncated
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
			evidence.DBLogEvidence = finalizePostgresDBLogEvidence(ctx, store, query, evidence.DBLogEvidence, maxBytes)
		} else {
			evidence.DBLogEvidence = nil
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
	evidence.SchemaVersion = PostgresEvidenceSchemaV1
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
	out.MissingEvidence = append([]string(nil), evidence.MissingEvidence...)
	out.CollectionErrors = append([]string(nil), evidence.CollectionErrors...)
	out.LockEvidence = clonePostgresLockEvidence(evidence.LockEvidence)
	out.DBLogEvidence = clonePostgresDBLogEvidence(evidence.DBLogEvidence)
	out.ApplicationLogEvidence = cloneApplicationLogEvidence(evidence.ApplicationLogEvidence)
	return &out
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

func postgresRecordCount(evidence *PostgresEvidenceResult) int {
	return len(evidence.Sessions) + len(evidence.WaitEvents) + len(evidence.TopSQL)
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
	if candidate.SampleTime > current.SampleTime {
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

func capPostgresEvidenceBytes(evidence *PostgresEvidenceResult, maxBytes int) (*PostgresEvidenceResult, error) {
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
	trimmed := clonePostgresEvidence(evidence)
	trimmed.Truncated = true
	trimmed.Reason = "truncated"
	trimmed.TopSQL = aggregatePostgresTopSQL(trimmed.TopSQL, postgresTopSQLAggregatedLimit)
	trimmed.RetainedCount = postgresRecordCount(trimmed)
	for {
		raw, err = json.Marshal(trimmed)
		if err != nil {
			return nil, err
		}
		if len(raw) <= maxBytes {
			return trimmed, nil
		}
		if len(trimmed.TopSQL) == 0 {
			break
		}
		// 聚合结果已按执行次数降序；从尾部继续缩减低优先级 SQL 组。
		trimmed.TopSQL = trimmed.TopSQL[:len(trimmed.TopSQL)-1]
		trimmed.RetainedCount = postgresRecordCount(trimmed)
	}
	trimmed.WaitEvents = nil
	trimmed.RetainedCount = postgresRecordCount(trimmed)
	for {
		raw, err = json.Marshal(trimmed)
		if err != nil {
			return nil, err
		}
		if len(raw) <= maxBytes {
			return trimmed, nil
		}
		if len(trimmed.Sessions) == 0 {
			return nil, errors.New("postgres evidence metadata exceeds payload limit")
		}
		trimmed.Sessions = trimmed.Sessions[:len(trimmed.Sessions)-1]
		trimmed.RetainedCount = postgresRecordCount(trimmed)
	}
}

func postgresEvidenceFailure(evidence *PostgresEvidenceResult, reason string) *PostgresEvidenceResult {
	evidence.Status = EvidenceStatusError
	evidence.Reason = reason
	evidence.Sessions = nil
	evidence.WaitEvents = nil
	evidence.TopSQL = nil
	evidence.LockEvidence = nil
	evidence.DBLogEvidence = nil
	evidence.RetainedCount = 0
	clearPostgresEvidenceID(evidence)
	return evidence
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
	if strings.EqualFold(strings.TrimSpace(session.WaitEventType), "lock") {
		return true
	}
	return postgresHasBlockedProcess(session.BlockedProcessID)
}

func postgresHasBlockedProcess(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	pids, valid := parsePostgresBlockingPIDs(value)
	if len(pids) > 0 {
		return true
	}
	// 非空但畸形的 blocked_process_id 仍是锁信号：必须留下 collection_error，
	// 不能因为无法解析就静默丢弃；0/-1 哨兵列表才表示无阻塞者。
	return !valid
}

func appendMissingEvidence(existing []string, missing string) []string {
	for _, item := range existing {
		if item == missing {
			return existing
		}
	}
	return append(existing, missing)
}
