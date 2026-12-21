package pglongtx

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// PG 长事务事实推导（adr 决策 4：事实由平台承担，模型不生产事实）。
// 迁移自旧引擎 postgres_diagnosis.go 的确定性构建器，逻辑保真；
// 输出从 ChatDiagnosisFact 换为 engine.Fact（Kind 分类 + Pointer 深链）。

// DeriveFacts 从证据集合推导确定性事实。
// payload 按类型断言：postgres_activity 主体 + 依附的 lock/db_log/application_log 快照。
func (s *Scenario) DeriveFacts(items []engine.Evidence) []engine.Fact {
	facts := make([]engine.Fact, 0, 8)
	for _, item := range items {
		if item.Status != "ok" {
			continue
		}
		switch payload := item.Payload.(type) {
		case *evidence.PostgresEvidenceResult:
			facts = append(facts, deriveActivityFacts(payload)...)
		case evidence.PostgresEvidenceResult:
			facts = append(facts, deriveActivityFacts(&payload)...)
		}
	}
	return facts
}

// deriveActivityFacts 从 PG 会话证据推导事实：会话现场 + 锁 + Top SQL + 数据库日志 + 应用日志。
func deriveActivityFacts(activity *evidence.PostgresEvidenceResult) []engine.Fact {
	if activity == nil || activity.Status != evidence.EvidenceStatusOK || activity.EvidenceID == "" {
		return nil
	}
	facts := make([]engine.Fact, 0, 8)
	for i, occurrence := range activity.ClassificationOccurrences() {
		if i >= 6 {
			break
		}
		session := occurrence.Session
		pointer := occurrence.PointerBase
		if pointer == "" {
			pointer = fmt.Sprintf("/sessions/%d", i)
		}
		facts = append(facts, engine.Fact{
			Kind:        "postgres_session",
			Statement:   sessionFactStatement(session),
			EvidenceIDs: []string{activity.EvidenceID},
			Pointer:     pointer,
		})
	}
	facts = append(facts, timelineFacts(activity)...)
	facts = append(facts, lockFacts(activity.LockEvidence)...)
	facts = append(facts, topSQLFacts(activity)...)
	facts = append(facts, dbLogFacts(activity.DBLogEvidence)...)
	facts = append(facts, workloadFacts(activity.WorkloadResolutionEvidence)...)
	facts = append(facts, appLogFacts(activity.ApplicationLogEvidence)...)
	facts = append(facts, traceFacts(activity.TraceEvidence)...)
	facts = append(facts, k8sWorkloadEventsFacts(activity.K8sWorkloadEventsEvidence)...)
	return facts
}

// sessionFactStatement 迁移自 postgresSessionFact，措辞保真（含自报名标注）。
func sessionFactStatement(session evidence.PostgresSession) string {
	parts := []string{fmt.Sprintf("会话 %d 状态 %s", session.SessionID, fallbackText(session.SessionStatus, "未知"))}
	if session.TransactionExecutionTime > 0 {
		parts = append(parts, fmt.Sprintf("事务持续 %d 秒", session.TransactionExecutionTime))
	}
	if session.SampleTime != "" {
		parts = append(parts, "采样时间 "+session.SampleTime)
	}
	if session.AppName != "" {
		parts = append(parts, "application_name 自报为 "+session.AppName)
	}
	if session.ClientAddress != "" {
		parts = append(parts, "客户端 "+session.ClientAddress)
	}
	if session.QueryID != "" {
		parts = append(parts, "Query ID "+session.QueryID)
	}
	if session.WaitEventType != "" || session.WaitEventName != "" {
		wait := "等待 " + fallbackText(session.WaitEventType, "未知") + "/" + fallbackText(session.WaitEventName, "未知")
		if strings.EqualFold(session.WaitEventType, "Client") && strings.EqualFold(session.WaitEventName, "ClientRead") {
			wait += "（数据库等待客户端下一命令，不是锁等待）"
		}
		parts = append(parts, wait)
	}
	if session.SQLOperation != "" {
		parts = append(parts, "SQL 操作 "+session.SQLOperation)
	}
	if session.SQLSummary != "" {
		parts = append(parts, "脱敏 SQL 摘要 "+session.SQLSummary)
	}
	if blocked := strings.TrimSpace(session.BlockedProcessID); blocked != "" {
		pids, valid := evidence.ParsePostgresBlockingPIDs(blocked)
		// 空数组与 0/-1 哨兵不是阻塞者；畸形值仍如实展示为需排查的锁信号。
		if len(pids) > 0 || !valid {
			parts = append(parts, "阻塞进程 "+blocked)
		}
	}
	return strings.Join(parts, "；")
}

// lockFacts 迁移自 postgresLockFacts。
func lockFacts(lock *evidence.PostgresLockEvidenceResult) []engine.Fact {
	if lock == nil || lock.Status != evidence.EvidenceStatusOK || lock.EvidenceID == "" {
		return nil
	}
	facts := make([]engine.Fact, 0, 3)
	for i, edge := range lock.Edges {
		if i >= 3 {
			break
		}
		parts := []string{fmt.Sprintf("锁阻塞关系：会话 %d 被会话 %d 阻塞", edge.Blocked.PID, edge.Blocking.PID)}
		if edge.SampleTime != "" {
			parts = append(parts, "采样时间 "+edge.SampleTime)
		}
		if edge.DatabaseName != "" {
			parts = append(parts, "数据库 "+edge.DatabaseName)
		}
		if edge.Blocking.Captured {
			blocking := "阻塞会话已采到"
			if edge.Blocking.SessionStatus != "" {
				blocking += "，状态 " + edge.Blocking.SessionStatus
			}
			if edge.Blocking.QueryID != "" {
				blocking += "，Query ID " + edge.Blocking.QueryID
			}
			parts = append(parts, blocking)
		} else {
			parts = append(parts, "阻塞会话未出现在同窗口返回样本中")
		}
		parts = append(parts, "锁模式和对象细节未由 RDS 历史会话 API 返回")
		facts = append(facts, engine.Fact{
			Kind:        "postgres_lock",
			Statement:   strings.Join(parts, "；"),
			EvidenceIDs: []string{lock.EvidenceID},
			Pointer:     fmt.Sprintf("/edges/%d", i),
		})
	}
	return facts
}

// topSQLFacts 迁移自 postgresTopSQLFacts：只保留与会话 Query ID 关联的条目。
func topSQLFacts(activity *evidence.PostgresEvidenceResult) []engine.Fact {
	queryIDs := map[string]struct{}{}
	for _, lifecycle := range activity.SessionLifecycles {
		for _, queryID := range lifecycle.QueryIDs {
			if queryID = strings.TrimSpace(queryID); queryID != "" {
				queryIDs[queryID] = struct{}{}
			}
		}
	}
	for _, session := range activity.AnalysisSessions() {
		if queryID := strings.TrimSpace(session.QueryID); queryID != "" {
			queryIDs[queryID] = struct{}{}
		}
	}
	topEvidenceID := activity.EvidenceID
	if activity.TopSQLEvidence != nil && activity.TopSQLEvidence.Status == evidence.EvidenceStatusOK && activity.TopSQLEvidence.EvidenceID != "" {
		topEvidenceID = activity.TopSQLEvidence.EvidenceID
	}
	facts := make([]engine.Fact, 0, 3)
	for i, item := range activity.TopSQLEntries() {
		if _, ok := queryIDs[strings.TrimSpace(item.QueryID)]; !ok || (item.SQLSummary == "" && item.SQLOperation == "") {
			continue
		}
		parts := []string{"关联 Top SQL", "Query ID " + item.QueryID}
		if item.SQLOperation != "" {
			parts = append(parts, "SQL 操作 "+item.SQLOperation)
		}
		if item.SQLSummary != "" {
			parts = append(parts, "脱敏 SQL 摘要 "+item.SQLSummary)
		}
		if item.SampleTime != "" {
			parts = append(parts, "采样时间 "+item.SampleTime)
		}
		facts = append(facts, engine.Fact{
			Kind:        "postgres_top_sql",
			Statement:   strings.Join(parts, "；"),
			EvidenceIDs: []string{topEvidenceID},
			Pointer:     fmt.Sprintf("/top_sql/%d", i),
		})
		if len(facts) == 3 {
			break
		}
	}
	return facts
}

func fallbackText(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
