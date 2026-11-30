package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/google/uuid"
)

const PostgresDBLogEvidenceSchemaV1 = "ai.postgres_db_log.v1"

// PostgresSlowLogEntry 是一条脱敏后的 RDS 慢日志统计记录。
// Count/Time/LockTime/Rows* 保留云上报告的原始字符串值：这些字段不是敏感数据，
// 且慢日志统计口径（时间单位等）以 RDS 返回为准，平台不臆造单位换算。
type PostgresSlowLogEntry struct {
	StartTime     string `json:"start_time,omitempty"`
	DatabaseName  string `json:"database_name,omitempty"`
	UserHash      string `json:"user_hash,omitempty"`
	ClientAddress string `json:"client_address,omitempty"`
	Type          string `json:"type,omitempty"`
	Count         string `json:"count,omitempty"`
	Time          string `json:"time,omitempty"`
	LockTime      string `json:"lock_time,omitempty"`
	RowsSent      string `json:"rows_sent,omitempty"`
	RowsExamined  string `json:"rows_examined,omitempty"`
	SQLOperation  string `json:"sql_operation,omitempty"`
	SQLHash       string `json:"sql_hash,omitempty"`
	SQLSummary    string `json:"sql_summary,omitempty"`
}

// PostgresErrorLogEntry 是一条脱敏后的 RDS 错误日志记录。
// ContentSummary 只保留首行脱敏摘要；DETAIL/CONTEXT 续行经脱敏后保留进 DetailSummary
// （死锁锁链、等待对象等关键诊断信息只在这里），STATEMENT/HINT 一律不落库，
// 只以 has_detail/has_statement 标记存在性，避免原文 SQL/业务参数进入证据。
// ErrorClass 是平台按固定规则对首行文本的确定性分类，不是模型推断。
type PostgresErrorLogEntry struct {
	Time           string `json:"time,omitempty"`
	Level          string `json:"level,omitempty"`
	ErrorClass     string `json:"error_class,omitempty"`
	ContentSummary string `json:"content_summary,omitempty"`
	DetailSummary  string `json:"detail_summary,omitempty"`
	HasDetail      bool   `json:"has_detail,omitempty"`
	HasStatement   bool   `json:"has_statement,omitempty"`
}

// PostgresDBLogEvidenceResult 是 postgres_db_log 类型的独立证据快照，
// 由 RDS 慢日志/错误日志只读 API 直接采集（collection_source 固定），
// 与 postgres_activity 同窗同实例；慢日志与错误日志相互独立计数，
// 单侧失败记入 missing_evidence/collection_errors，不影响另一侧已采数据。
type PostgresDBLogEvidenceResult struct {
	Status             string                  `json:"status"`
	Reason             string                  `json:"reason,omitempty"`
	EvidenceID         string                  `json:"evidence_id,omitempty"`
	SchemaVersion      string                  `json:"schema_version,omitempty"`
	Provider           string                  `json:"provider,omitempty"`
	TraceID            string                  `json:"trace_id,omitempty"`
	ProjectID          string                  `json:"project_id,omitempty"`
	ResourceID         string                  `json:"resource_id,omitempty"`
	InstanceID         string                  `json:"instance_id,omitempty"`
	WindowStart        int64                   `json:"window_start,omitempty"`
	WindowEnd          int64                   `json:"window_end,omitempty"`
	CollectedAt        int64                   `json:"collected_at,omitempty"`
	OriginalCount      int                     `json:"original_count"`
	RetainedCount      int                     `json:"retained_count"`
	Truncated          bool                    `json:"truncated,omitempty"`
	SlowLogTotalCount  int32                   `json:"slow_log_total_count"`
	ErrorLogTotalCount int32                   `json:"error_log_total_count"`
	CollectionSource   string                  `json:"collection_source"`
	Limitations        []string                `json:"limitations,omitempty"`
	MissingEvidence    []string                `json:"missing_evidence,omitempty"`
	CollectionErrors   []string                `json:"collection_errors,omitempty"`
	SlowLogs           []PostgresSlowLogEntry  `json:"slow_logs,omitempty"`
	ErrorLogs          []PostgresErrorLogEntry `json:"error_logs,omitempty"`
}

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
