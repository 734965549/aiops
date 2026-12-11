package application

import aievidence "github.com/734965549/aiops/internal/ai/evidence"

// postgresSessionEndTopPIDs 是为多少个诊断优先级最高的 pid 派生结束方式事件。
const postgresSessionEndTopPIDs = 10

// attachPostgresSessionEndEvents 在数据库日志定稿前，用本次生命周期 Top N pid 与已解析 pid 的
// 错误日志派生结束方式事件。事件自带锚点 `/session_end_events/{i}`，不依赖 error_logs 下标，
// 因此后续字节裁剪淘汰日志条目不会让事件锚点失效。
// 生命周期为空（v1 activity）或日志非 ok 时原样返回，不臆造事件。
func attachPostgresSessionEndEvents(dbLog *PostgresDBLogEvidenceResult, lifecycles []PostgresSessionLifecycle) *PostgresDBLogEvidenceResult {
	if dbLog == nil || dbLog.Status != EvidenceStatusOK || len(lifecycles) == 0 || len(dbLog.ErrorLogs) == 0 {
		return dbLog
	}
	dbLog.SessionEndEvents = aievidence.DeriveSessionEndEvents(lifecycles, dbLog.ErrorLogs, postgresSessionEndTopPIDs)
	return dbLog
}

// postgresSessionEndCoverage 评估“事务如何结束”证据：它是应用原因判断的前置，但在 v1 profile 中是可选项。
// 原因文本区分三种缺失：日志本身不可用、日志格式无法解析 pid、窗口内没有 Top pid 的结束日志。
func postgresSessionEndCoverage(postgres *PostgresEvidenceResult) (status, evidenceID, reason string) {
	if postgres == nil || postgres.DBLogEvidence == nil {
		return EvidenceCoverageOptional, "", "postgres db log evidence not collected"
	}
	dbLog := postgres.DBLogEvidence
	if dbLog.Status != EvidenceStatusOK || dbLog.EvidenceID == "" {
		return EvidenceCoverageOptional, "", fallbackDiagnosisText(dbLog.Reason, dbLog.Status)
	}
	if len(dbLog.SessionEndEvents) > 0 {
		return EvidenceCoverageOK, dbLog.EvidenceID, ""
	}
	switch {
	case dbLog.ErrorLogPIDUnparsed > 0 && dbLog.ErrorLogPIDParsed == 0:
		return EvidenceCoveragePartial, dbLog.EvidenceID, "error_log_pid_unparsed"
	case dbLog.Truncated:
		return EvidenceCoverageOptional, dbLog.EvidenceID, "no session end log for top pids in retained window (error log truncated)"
	default:
		return EvidenceCoverageOptional, dbLog.EvidenceID, "no session end log for top pids in window"
	}
}
