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
	for _, session := range activity.Sessions {
		if sessionHasLockWait(session) {
			out = appendUniqueMissing(out, "postgres_lock")
			break
		}
	}
	// application_logs 追加条件与分类控制流保真：只在无留证锁边且确认
	// 空闲长事务（分类到达 idle 分支）时追加。
	for _, session := range activity.Sessions {
		if isIdleInTransaction(session) {
			if activity.ApplicationLogEvidence == nil ||
				activity.ApplicationLogEvidence.Status != evidence.EvidenceStatusOK ||
				len(activity.ApplicationLogEvidence.Entries) == 0 {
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
