package pglongtx

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/evidence"
)

// MissingEvidence 派生 PG 长事务诊断的缺失证据列表（单一实现，adr 决策 4：
// 场景知识归场景包）。顺序契约保真自旧引擎：
// 基础为采集器上报缺口，其后按 错误状态 > 锁信号无留证边 > 空闲事务缺应用日志
// 追加；锁边已留证时不再追加任何项（锁等待已升级分类，证据链完整）。
func MissingEvidence(activity *evidence.PostgresEvidenceResult) []string {
	if activity == nil {
		return []string{"postgres_activity", "postgres_lock", "postgres_wait_events", "postgres_top_sql"}
	}
	out := append([]string{}, activity.MissingEvidence...)
	if activity.Status != evidence.EvidenceStatusOK {
		out = appendUniqueMissing(out, "postgres_activity")
		out = appendUniqueMissing(out, "postgres_lock")
		return out
	}
	if len(lockEdgesOf(activity)) > 0 {
		return out
	}
	if activity.LockWaitSignalPresent() {
		out = appendUniqueMissing(out, "postgres_lock")
	}
	// application_logs 追加条件与分类控制流保真：只在无留证锁边且确认
	// 空闲长事务（分类到达 idle 分支）时追加。调用链与应用日志是“二选一”组
	// （design §6.5）：trace 已命中本实例 db span 时应用侧问题已被回答，
	// 不再把 application_logs 列为缺失（P1-4b）。
	for _, occurrence := range activity.ClassificationOccurrences() {
		session := occurrence.Session
		if isIdleInTransaction(session) {
			logsHit := activity.ApplicationLogEvidence != nil &&
				activity.ApplicationLogEvidence.Status == evidence.EvidenceStatusOK &&
				len(activity.ApplicationLogEvidence.Entries) > 0
			traceHit := activity.TraceEvidence != nil &&
				activity.TraceEvidence.Status == evidence.EvidenceStatusOK &&
				len(activity.TraceEvidence.Spans) > 0
			if !logsHit && !traceHit {
				out = appendUniqueMissing(out, "application_logs")
			}
			break
		}
	}
	return out
}

func isIdleInTransaction(session evidence.PostgresSession) bool {
	return session.TransactionExecutionTime > 0 && strings.EqualFold(session.SessionStatus, "idle in transaction")
}

func appendUniqueMissing(existing []string, missing string) []string {
	for _, item := range existing {
		if item == missing {
			return existing
		}
	}
	return append(existing, missing)
}
