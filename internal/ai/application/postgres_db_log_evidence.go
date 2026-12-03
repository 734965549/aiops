package application

import (
	"github.com/734965549/aiops/internal/ai/evidence"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/google/uuid"
)

// postgres_db_log 证据类型已迁至 internal/ai/evidence；别名保持迁移期兼容。
const PostgresDBLogEvidenceSchemaV1 = evidence.PostgresDBLogEvidenceSchemaV1

type (
	PostgresSlowLogEntry         = evidence.PostgresSlowLogEntry
	PostgresErrorLogEntry        = evidence.PostgresErrorLogEntry
	PostgresDBLogEvidenceResult  = evidence.PostgresDBLogEvidenceResult
)

func clonePostgresDBLogEvidence(evidence *PostgresDBLogEvidenceResult) *PostgresDBLogEvidenceResult {
	if evidence == nil {
		return nil
	}
	out := *evidence
	out.Limitations = append([]string(nil), evidence.Limitations...)
	out.MissingEvidence = append([]string(nil), evidence.MissingEvidence...)
	out.CollectionErrors = append([]string(nil), evidence.CollectionErrors...)
	out.SlowLogs = append([]PostgresSlowLogEntry(nil), evidence.SlowLogs...)
	out.ErrorLogs = append([]PostgresErrorLogEntry(nil), evidence.ErrorLogs...)
	return &out
}

func postgresDBLogRecordCount(evidence *PostgresDBLogEvidenceResult) int {
	return len(evidence.SlowLogs) + len(evidence.ErrorLogs)
}

// capPostgresDBLogEvidenceBytes 按字节限额裁剪日志证据：两侧轮流从尾部逐条丢弃
// （每轮丢条目数较多的一侧，持平先丢错误日志条目——慢日志单条统计价值更高），
// 保证限额内两侧都有代表而不是慢日志整段归零；计数与 truncated 标记始终保留。
func capPostgresDBLogEvidenceBytes(evidence *PostgresDBLogEvidenceResult, maxBytes int) (*PostgresDBLogEvidenceResult, error) {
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
	trimmed := clonePostgresDBLogEvidence(evidence)
	trimmed.Truncated = true
	trimmed.Reason = "truncated"
	for {
		raw, err = json.Marshal(trimmed)
		if err != nil {
			return nil, err
		}
		if len(raw) <= maxBytes {
			trimmed.RetainedCount = postgresDBLogRecordCount(trimmed)
			return trimmed, nil
		}
		switch {
		case len(trimmed.SlowLogs) == 0 && len(trimmed.ErrorLogs) == 0:
			return nil, errors.New("postgres db log evidence metadata exceeds payload limit")
		case len(trimmed.SlowLogs) > len(trimmed.ErrorLogs):
			trimmed.SlowLogs = trimmed.SlowLogs[:len(trimmed.SlowLogs)-1]
		default:
			trimmed.ErrorLogs = trimmed.ErrorLogs[:len(trimmed.ErrorLogs)-1]
		}
	}
}

// finalizePostgresDBLogEvidence 定稿数据库日志快照：补齐元数据、裁剪、落库。
// db log 是可选证据：持久化失败时清空条目与 evidence_id 并以 error 状态留痕，
// 不把未持久化数据交给模型作事实，但不因此让整个 activity 证据失败。
func finalizePostgresDBLogEvidence(ctx context.Context, store PostgresEvidenceStore, query PostgresEvidenceQuery, result *PostgresDBLogEvidenceResult, maxBytes int) *PostgresDBLogEvidenceResult {
	evidence := clonePostgresDBLogEvidence(result)
	if evidence == nil {
		evidence = &PostgresDBLogEvidenceResult{Status: EvidenceStatusError, Reason: "empty postgres db log evidence result"}
	}
	if evidence.Status == "" {
		evidence.Status = EvidenceStatusOK
	}
	if evidence.SchemaVersion == "" {
		evidence.SchemaVersion = PostgresDBLogEvidenceSchemaV1
	}
	if strings.TrimSpace(evidence.EvidenceID) == "" {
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
	if evidence.Status != EvidenceStatusOK {
		evidence.SlowLogs = nil
		evidence.ErrorLogs = nil
		evidence.RetainedCount = 0
		return evidence
	}
	evidence.OriginalCount = postgresDBLogRecordCount(evidence)
	evidence.RetainedCount = evidence.OriginalCount
	capped, err := capPostgresDBLogEvidenceBytes(evidence, maxBytes)
	if err != nil {
		return failPostgresDBLogEvidence(evidence, "postgres_db_log_snapshot_encode_failed")
	}
	evidence = capped
	if store == nil {
		return failPostgresDBLogEvidence(evidence, "postgres_db_log_snapshot_store_disabled")
	}
	if err := store.SavePostgresDBLog(ctx, query, evidence); err != nil {
		return failPostgresDBLogEvidence(evidence, "postgres_db_log_snapshot_persist_failed")
	}
	return evidence
}

func failPostgresDBLogEvidence(evidence *PostgresDBLogEvidenceResult, reason string) *PostgresDBLogEvidenceResult {
	evidence.Status = EvidenceStatusError
	evidence.Reason = reason
	evidence.SlowLogs = nil
	evidence.ErrorLogs = nil
	evidence.RetainedCount = 0
	evidence.EvidenceID = ""
	return evidence
}
