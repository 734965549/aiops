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
				return []ChatInference{{
					Statement:  fmt.Sprintf("会话 %d 是空闲长事务；这只确认事务长期未结束，不确认应用代码级最终根因", session.SessionID),
					Confidence: InferenceConfidenceHigh,
					Evidence: []ChatEvidenceAnchor{
						{EvidenceID: evidence.EvidenceID, Pointer: fmt.Sprintf("/sessions/%d/session_status", i)},
						{EvidenceID: evidence.EvidenceID, Pointer: fmt.Sprintf("/sessions/%d/transaction_execution_time", i)},
					},
				}}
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
