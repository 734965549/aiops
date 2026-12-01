package application

import (
	"fmt"
	"strings"
)

// buildPostgresPlatformInferences 把平台长事务分类规则转换为结构化推断。
// 这些推断不是模型自由表达：措辞只覆盖证据直接支持的分类，应用级最终原因仍不得确认。
func buildPostgresPlatformInferences(diagnosis *ChatDiagnosis, evidence *PostgresEvidenceResult) []ChatInference {
	if diagnosis == nil || evidence == nil || evidence.Status != EvidenceStatusOK {
		return []ChatInference{}
	}
	switch diagnosis.RootCause.Code {
	case "idle_in_transaction":
		for i, session := range evidence.Sessions {
			if session.TransactionExecutionTime > 0 && strings.EqualFold(session.SessionStatus, "idle in transaction") {
				inferences := []ChatInference{{
					Statement:  fmt.Sprintf("会话 %d 是空闲长事务；这只确认事务长期未结束，不确认应用代码级最终根因", session.SessionID),
					Confidence: InferenceConfidenceHigh,
					Evidence: []ChatEvidenceAnchor{
						{EvidenceID: evidence.EvidenceID, Pointer: fmt.Sprintf("/sessions/%d/session_status", i)},
						{EvidenceID: evidence.EvidenceID, Pointer: fmt.Sprintf("/sessions/%d/transaction_execution_time", i)},
					},
				}}
				if sig := postgresIdleSessionTimeoutSignal(evidence); sig != nil {
					inferences = append(inferences, *sig)
				}
				return inferences
			}
		}
	case "active_long_query":
		for i, session := range evidence.Sessions {
			if session.TransactionExecutionTime > 0 && strings.EqualFold(session.SessionStatus, "active") && !postgresSessionHasLockWait(session) {
				return []ChatInference{{
					Statement:  fmt.Sprintf("会话 %d 更可能是活跃长 SQL；SQL 慢因和执行计划变化仍未证实", session.SessionID),
					Confidence: InferenceConfidenceMedium,
					Evidence: []ChatEvidenceAnchor{
						{EvidenceID: evidence.EvidenceID, Pointer: fmt.Sprintf("/sessions/%d/session_status", i)},
						{EvidenceID: evidence.EvidenceID, Pointer: fmt.Sprintf("/sessions/%d/transaction_execution_time", i)},
					},
				}}
			}
		}
	case "lock_wait":
		lock := evidence.LockEvidence
		if lock != nil && lock.Status == EvidenceStatusOK && len(lock.Edges) > 0 {
			edge := lock.Edges[0]
			return []ChatInference{{
				Statement:  fmt.Sprintf("会话 %d 的锁等待由会话 %d 直接阻塞；阻塞者根因和是否应处置仍需人工复核", edge.Blocked.PID, edge.Blocking.PID),
				Confidence: InferenceConfidenceMedium,
				Evidence: []ChatEvidenceAnchor{
					{EvidenceID: lock.EvidenceID, Pointer: "/edges/0/blocked/pid"},
					{EvidenceID: lock.EvidenceID, Pointer: "/edges/0/blocking/pid"},
				},
			}}
		}
	}
	return []ChatInference{}
}

// postgresIdleSessionTimeoutSignal 识别数据库侧主动清理空闲会话的证据。
// 命中说明实例配置了 idle-session 类超时保护：长事务最终会被数据库终止，
// 但被 kill 的连接对应用而言就是连接中断故障；该推断只陈述日志证据直接支持的内容。
func postgresIdleSessionTimeoutSignal(evidence *PostgresEvidenceResult) *ChatInference {
	dblog := evidence.DBLogEvidence
	if dblog == nil || dblog.Status != EvidenceStatusOK || dblog.EvidenceID == "" {
		return nil
	}
	count := 0
	firstIndex := -1
	for i, entry := range dblog.ErrorLogs {
		if entry.ErrorClass != "idle_session_timeout" {
			continue
		}
		count++
		if firstIndex < 0 {
			firstIndex = i
		}
	}
	if count == 0 {
		return nil
	}
	return &ChatInference{
		Statement:  fmt.Sprintf("数据库在窗口内主动终止了 %d 个空闲连接（idle-session timeout）：实例存在库侧超时保护，长事务最终会被数据库清理，但被终止的连接对应用表现为连接中断", count),
		Confidence: InferenceConfidenceHigh,
		Evidence: []ChatEvidenceAnchor{
			{EvidenceID: dblog.EvidenceID, Pointer: fmt.Sprintf("/error_logs/%d", firstIndex)},
		},
	}
}
