package application

import (
	"fmt"
	"strings"
)

type ChatDiagnosisFact struct {
	Statement  string `json:"statement"`
	EvidenceID string `json:"evidence_id,omitempty"`
	Pointer    string `json:"pointer,omitempty"`
}

type ChatRootCause struct {
	Status      string   `json:"status"`
	Code        string   `json:"code"`
	Statement   string   `json:"statement"`
	EvidenceIDs []string `json:"evidence_ids"`
}

type ChatHypothesis struct {
	Code            string   `json:"code"`
	Statement       string   `json:"statement"`
	MissingEvidence []string `json:"missing_evidence"`
}

// 诊断场景标记（不进 JSON，仅供服务端区分回答组装策略）。
const (
	DiagnosisScenarioPostgresLongTransaction = "postgres_long_transaction"
	DiagnosisScenarioGeneric                 = "generic"
)

type ChatDiagnosis struct {
	Facts           []ChatDiagnosisFact `json:"facts"`
	RootCause       ChatRootCause       `json:"root_cause"`
	Hypotheses      []ChatHypothesis    `json:"hypotheses"`
	MissingEvidence []string            `json:"missing_evidence"`
	metricConfirmed bool                `json:"-"`
	scenario        string              `json:"-"`
}

func buildPostgresDiagnosis(data *chatContextData) *ChatDiagnosis {
	if data == nil || (!isPostgresLongTransactionAlert(data.Alert) && !hasPostgresLongTransactionMetric(data.Evidence)) {
		return nil
	}
	diagnosis := &ChatDiagnosis{
		Facts: buildPlatformFacts(data), Hypotheses: []ChatHypothesis{}, MissingEvidence: []string{},
		metricConfirmed: hasPostgresLongTransactionMetric(data.Evidence),
		RootCause:       ChatRootCause{Status: "undetermined", Code: "undetermined", EvidenceIDs: []string{}},
		scenario:        DiagnosisScenarioPostgresLongTransaction,
	}
	activity := data.Postgres
	if activity == nil {
		diagnosis.RootCause.Statement = "根因未定：尚未取得 PostgreSQL 历史会话现场"
		diagnosis.MissingEvidence = []string{"postgres_activity", "postgres_wait_events", "postgres_top_sql"}
		diagnosis.Hypotheses = postgresUndeterminedHypotheses(diagnosis.MissingEvidence)
		return diagnosis
	}
	diagnosis.MissingEvidence = append([]string{}, activity.MissingEvidence...)
	if activity.Status == EvidenceStatusOK && activity.EvidenceID != "" {
		diagnosis.RootCause.EvidenceIDs = []string{activity.EvidenceID}
		for i, session := range activity.Sessions {
			if i >= 6 {
				break
			}
			diagnosis.Facts = append(diagnosis.Facts, ChatDiagnosisFact{
				Statement: postgresSessionFact(session), EvidenceID: activity.EvidenceID, Pointer: fmt.Sprintf("/sessions/%d", i),
			})
		}
		diagnosis.Facts = append(diagnosis.Facts, postgresTopSQLFacts(activity)...)
	}
	classifyPostgresRootCause(diagnosis, activity)
	if diagnosis.RootCause.Status == "undetermined" {
		diagnosis.Hypotheses = postgresUndeterminedHypotheses(diagnosis.MissingEvidence)
	}
	return diagnosis
}

func hasPostgresLongTransactionMetric(evidence *MetricEvidenceResult) bool {
	if evidence == nil || evidence.Status != EvidenceStatusOK {
		return false
	}
	for _, metric := range evidence.Metrics {
		if !isPostgresLongTransaction(metric.Namespace, metric.Metric) {
			continue
		}
		if metric.First != nil || metric.Peak != nil || metric.Last != nil || len(metric.Points) > 0 || metric.BreachPoints > 0 {
			return true
		}
	}
	return false
}

func formatDiagnosisFloat(value *float64) string {
	if value == nil {
		return "无数据"
	}
	return fmt.Sprintf("%g", *value)
}

func postgresSessionFact(session PostgresSession) string {
	parts := []string{fmt.Sprintf("会话 %d 状态 %s", session.SessionID, fallbackDiagnosisText(session.SessionStatus, "未知"))}
	if session.TransactionExecutionTime > 0 {
		parts = append(parts, fmt.Sprintf("事务持续 %d 秒", session.TransactionExecutionTime))
	}
	if session.SampleTime != "" {
		parts = append(parts, "采样时间 "+session.SampleTime)
	}
	if session.AppName != "" {
		parts = append(parts, "应用 "+session.AppName)
	}
	if session.QueryID != "" {
		parts = append(parts, "Query ID "+session.QueryID)
	}
	if session.WaitEventType != "" || session.WaitEventName != "" {
		wait := "等待 " + fallbackDiagnosisText(session.WaitEventType, "未知") + "/" + fallbackDiagnosisText(session.WaitEventName, "未知")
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
	if blocked := strings.TrimSpace(session.BlockedProcessID); postgresHasBlockedProcess(blocked) {
		parts = append(parts, "阻塞进程 "+blocked)
	}
	return strings.Join(parts, "；")
}

func postgresTopSQLFacts(evidence *PostgresEvidenceResult) []ChatDiagnosisFact {
	queryIDs := map[string]struct{}{}
	for _, session := range evidence.Sessions {
		if queryID := strings.TrimSpace(session.QueryID); queryID != "" {
			queryIDs[queryID] = struct{}{}
		}
	}
	facts := []ChatDiagnosisFact{}
	for i, item := range evidence.TopSQL {
		if _, ok := queryIDs[strings.TrimSpace(item.QueryID)]; !ok || item.SQLSummary == "" && item.SQLOperation == "" {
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
		facts = append(facts, ChatDiagnosisFact{
			Statement: strings.Join(parts, "；"), EvidenceID: evidence.EvidenceID, Pointer: fmt.Sprintf("/top_sql/%d", i),
		})
		if len(facts) == 3 {
			break
		}
	}
	return facts
}

func fallbackDiagnosisText(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func classifyPostgresRootCause(diagnosis *ChatDiagnosis, evidence *PostgresEvidenceResult) {
	if evidence.Status != EvidenceStatusOK {
		diagnosis.RootCause.Statement = "根因未定：PostgreSQL 现场采集失败或不可用（" + fallbackDiagnosisText(evidence.Reason, evidence.Status) + "）"
		diagnosis.MissingEvidence = appendMissingEvidence(diagnosis.MissingEvidence, "postgres_activity")
		return
	}
	for _, session := range evidence.Sessions {
		if postgresSessionHasLockWait(session) {
			diagnosis.RootCause.Status = "suspected"
			diagnosis.RootCause.Code = "lock_wait"
			if postgresHasAnyBlockedProcess(evidence.Sessions) {
				diagnosis.RootCause.Statement = "历史会话存在锁等待及直接阻塞者；阻塞链根因仍需人工复核"
			} else {
				diagnosis.RootCause.Statement = "历史会话存在锁等待，但未返回直接阻塞进程；阻塞链根因仍需人工复核"
			}
			return
		}
	}
	for _, session := range evidence.Sessions {
		if strings.EqualFold(session.SessionStatus, "idle in transaction") && session.TransactionExecutionTime > 0 {
			diagnosis.RootCause.Status = "confirmed"
			diagnosis.RootCause.Code = "idle_in_transaction"
			diagnosis.RootCause.Statement = "已确认历史会话存在空闲长事务；应用为何未结束事务仍未定，需结合脱敏 SQL 摘要与应用日志确认"
			diagnosis.MissingEvidence = appendMissingEvidence(diagnosis.MissingEvidence, "application_logs")
			return
		}
	}
	for _, session := range evidence.Sessions {
		if strings.EqualFold(session.SessionStatus, "active") && session.TransactionExecutionTime > 0 {
			diagnosis.RootCause.Status = "suspected"
			diagnosis.RootCause.Code = "active_long_query"
			diagnosis.RootCause.Statement = "历史会话存在活跃长 SQL；慢因需结合 Query ID、执行计划和等待事件确认"
			return
		}
	}
	diagnosis.RootCause.Statement = "根因未定：历史窗口内未采到可分类的长事务会话，不能据此反推当时不存在长事务"
}

func postgresUndeterminedHypotheses(missing []string) []ChatHypothesis {
	missing = append([]string{}, missing...)
	return []ChatHypothesis{
		{Code: "idle_in_transaction", Statement: "可能存在空闲事务，尚未证实", MissingEvidence: append([]string{}, missing...)},
		{Code: "active_long_query", Statement: "可能存在活跃长 SQL，尚未证实", MissingEvidence: append([]string{}, missing...)},
		{Code: "lock_wait", Statement: "可能存在锁等待，尚未证实", MissingEvidence: append([]string{}, missing...)},
	}
}

func postgresDiagnosisEvidenceLines(diagnosis *ChatDiagnosis) []string {
	if diagnosis == nil {
		return nil
	}
	out := make([]string, 0, len(diagnosis.Facts)+1)
	for _, fact := range diagnosis.Facts {
		if fact.EvidenceID != "" {
			out = append(out, fact.Statement+"（"+fact.EvidenceID+"）")
		} else {
			out = append(out, fact.Statement)
		}
	}
	if len(out) == 0 {
		out = append(out, diagnosis.RootCause.Statement)
	}
	return out
}

func postgresHasAnyBlockedProcess(sessions []PostgresSession) bool {
	for _, session := range sessions {
		if postgresHasBlockedProcess(session.BlockedProcessID) {
			return true
		}
	}
	return false
}

func postgresDiagnosisSummary(diagnosis *ChatDiagnosis) string {
	if diagnosis == nil {
		return ""
	}
	switch diagnosis.RootCause.Code {
	case "idle_in_transaction":
		return "已确认存在空闲长事务；应用为何未及时提交或回滚仍未定，需结合 Query ID、脱敏 SQL 摘要和应用日志核对。"
	case "active_long_query":
		return "历史会话显示存在活跃长 SQL；SQL 为什么慢仍需结合 Query ID 和执行计划确认。"
	case "lock_wait":
		return diagnosis.RootCause.Statement + "。"
	default:
		if diagnosis.metricConfirmed {
			return "长事务指标异常已确认，但当前证据不足，根因未定；空闲事务、慢 SQL 和锁等待均不能直接认定。"
		}
		return "长事务根因未定：当前证据不足以确认指标或会话类型，不能直接认定空闲事务、慢 SQL 或锁等待。"
	}
}

// postgresLongTransactionTemplateVersion 是长事务诊断模板版本标识，
// 随建议来源标注暴露，供回放核验"该建议出自哪版平台规则"。
const postgresLongTransactionTemplateVersion = "postgres-long-transaction.v1"

// postgresRecommendationItems 把平台模板生成的建议标注为可回放来源。
func postgresRecommendationItems(recommendations []string) []RecommendationItem {
	if len(recommendations) == 0 {
		return nil
	}
	items := make([]RecommendationItem, 0, len(recommendations))
	for _, statement := range recommendations {
		items = append(items, RecommendationItem{
			Statement:  statement,
			SourceType: RecommendationSourcePlatformRule,
			SourceID:   postgresLongTransactionTemplateVersion,
		})
	}
	return items
}

func postgresDiagnosisRecommendations(diagnosis *ChatDiagnosis) []string {
	if diagnosis == nil {
		return nil
	}
	switch diagnosis.RootCause.Code {
	case "idle_in_transaction":
		return []string{"按会话 Query ID、脱敏 SQL 摘要和应用名核对提交/回滚及连接池归还路径，并补充同事务窗口的应用日志；需要终止事务时，只生成待人工确认的处置计划。"}
	case "active_long_query":
		return []string{"按 Query ID 核对执行计划、等待事件和资源瓶颈，不直接认定慢 SQL 的具体原因。"}
	case "lock_wait":
		return []string{"核对 blocked / blocking PID 对应事务，不直接 kill 会话；需要处置时进入 Execution 人工确认。"}
	default:
		return []string{"补齐 RDS 历史会话、等待事件和 Top SQL 证据；证据不足时不直接调整根因相关阈值或执行终止操作。"}
	}
}
