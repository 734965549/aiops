package pglongtx

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// 长事务确定性根因分类（迁移自 classifyPostgresRootCause，adr 决策 4：
// 事实与分类由平台承担）。分类优先级保真：
// 已留证锁阻塞 > 空闲长事务 > 活跃长 SQL > 未定；
// 锁结论必须有已留证的 blocked/blocking 关系，wait_event 信号只作假设。

// Classify 实现 engine.Scenario；evidence 中找 postgres_activity payload 分类。
func (s *Scenario) Classify(_ []engine.Fact, items []engine.Evidence) *engine.RootCause {
	activity := activityPayload(items)
	if activity == nil {
		return nil
	}
	if activity.Status != evidence.EvidenceStatusOK {
		return nil // 采集失败时不分类，由事实与缺失证据陈述承载
	}
	// 1. 已留证锁阻塞关系 -> suspected lock_wait。
	if edges := lockEdgesOf(activity); len(edges) > 0 {
		first := edges[0]
		return &engine.RootCause{
			Code:       "lock_wait",
			Confidence: "medium",
			Summary: fmt.Sprintf("历史会话存在锁等待：会话 %d 被会话 %d 阻塞；阻塞链根因仍需人工复核",
				first.Blocked.PID, first.Blocking.PID),
			EvidenceIDs: lockEvidenceIDsOf(activity.LockEvidence),
		}
	}
	// 2. 空闲长事务 -> confirmed idle_in_transaction。
	for _, occurrence := range activity.ClassificationOccurrences() {
		session := occurrence.Session
		if strings.EqualFold(session.SessionStatus, "idle in transaction") && session.TransactionExecutionTime > 0 {
			summary := "已确认历史会话存在空闲长事务；应用为何未结束事务仍未定，需结合脱敏 SQL 摘要与应用日志确认"
			if stats := summarizeByStatus(activity, "idle in transaction", false); stats != nil {
				summary = fmt.Sprintf("已确认 %d/%d 条保留会话为空闲长事务，最长 %d 秒；应用为何未结束事务仍未定",
					stats.count, stats.total, stats.maxSeconds)
			}
			return &engine.RootCause{
				Code:        "idle_in_transaction",
				Confidence:  "high",
				Summary:     summary,
				EvidenceIDs: evidenceIDsOf(activity),
			}
		}
	}
	// 3. 活跃长 SQL（非锁等待）-> suspected active_long_query。
	for _, occurrence := range activity.ClassificationOccurrences() {
		session := occurrence.Session
		if strings.EqualFold(session.SessionStatus, "active") && session.TransactionExecutionTime > 0 && !sessionHasLockWait(session) {
			return &engine.RootCause{
				Code:        "active_long_query",
				Confidence:  "medium",
				Summary:     "历史会话存在活跃长 SQL；慢因需结合 Query ID、执行计划和等待事件确认",
				EvidenceIDs: evidenceIDsOf(activity),
			}
		}
	}
	return nil
}

// activityPayload 从证据集合提取 postgres_activity 类型化载荷。
func activityPayload(items []engine.Evidence) *evidence.PostgresEvidenceResult {
	for _, item := range items {
		switch payload := item.Payload.(type) {
		case *evidence.PostgresEvidenceResult:
			return payload
		case evidence.PostgresEvidenceResult:
			return &payload
		}
	}
	return nil
}

func lockEdgesOf(activity *evidence.PostgresEvidenceResult) []evidence.PostgresLockEdge {
	if activity == nil || activity.LockEvidence == nil {
		return nil
	}
	lock := activity.LockEvidence
	if lock.Status != evidence.EvidenceStatusOK || lock.EvidenceID == "" || len(lock.Edges) == 0 {
		return nil
	}
	return lock.Edges
}

// sessionHasLockWait 使用 evidence 包的单一阻塞 PID 解析语义：
// Lock 类型等待事件，或 blocked_process_id 含有效/畸形阻塞者才视为锁等待信号。
func sessionHasLockWait(session evidence.PostgresSession) bool {
	return evidence.PostgresSessionHasLockWait(session)
}

type statusSummary struct {
	count      int
	total      int
	maxSeconds int32
	sample     evidence.PostgresSession
}

// summarizeByStatus 迁移自 summarizePostgresSessionsByStatus（计核+样本选择保真：
// 最长时长优先，并列时取 session id 较小者——与旧引擎逐行一致）。
func summarizeByStatus(activity *evidence.PostgresEvidenceResult, status string, skipLockWait bool) *statusSummary {
	if activity == nil {
		return nil
	}
	out := &statusSummary{total: len(activity.ClassificationOccurrences())}
	for _, occurrence := range activity.ClassificationOccurrences() {
		session := occurrence.Session
		if !strings.EqualFold(session.SessionStatus, status) || session.TransactionExecutionTime <= 0 {
			continue
		}
		if skipLockWait && sessionHasLockWait(session) {
			continue
		}
		out.count++
		if session.TransactionExecutionTime > out.maxSeconds ||
			(session.TransactionExecutionTime == out.maxSeconds && (out.sample.SessionID == 0 || session.SessionID < out.sample.SessionID)) {
			out.maxSeconds = session.TransactionExecutionTime
			out.sample = session
		}
	}
	if out.count == 0 {
		return nil
	}
	return out
}

func evidenceIDsOf(result *evidence.PostgresEvidenceResult) []string {
	if result == nil || result.EvidenceID == "" {
		return nil
	}
	return []string{result.EvidenceID}
}

func lockEvidenceIDsOf(lock *evidence.PostgresLockEvidenceResult) []string {
	if lock == nil || lock.EvidenceID == "" {
		return nil
	}
	return []string{lock.EvidenceID}
}
