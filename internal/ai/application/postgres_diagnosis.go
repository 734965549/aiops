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
	Facts              []ChatDiagnosisFact         `json:"facts"`
	Inferences         []ChatInference             `json:"inferences"`
	Coverage           *EvidenceCoverage           `json:"evidence_coverage,omitempty"`
	RootCause          ChatRootCause               `json:"root_cause"`
	Hypotheses         []ChatHypothesis            `json:"hypotheses"`
	MissingEvidence    []string                    `json:"missing_evidence"`
	metricConfirmed    bool                        `json:"-"`
	scenario           string                      `json:"-"`
	idleTransactions   *postgresSessionStatusFacts `json:"-"`
	activeTransactions *postgresSessionStatusFacts `json:"-"`
	factAnchors        []string                    `json:"-"`
}

// postgresSessionStatusFacts 汇总某类长事务会话，供确定性分类与模型失败时的
// 兜底模板复用。该结构不进 JSON：诊断事实仍以 facts/root_cause 持久化。
type postgresSessionStatusFacts struct {
	Count      int
	Total      int
	MaxSeconds int32
	Sample     PostgresSession
}

func buildPostgresDiagnosis(data *chatContextData) *ChatDiagnosis {
	if data == nil || (!isPostgresLongTransactionAlert(data.Alert) && !hasPostgresLongTransactionMetric(data.Evidence)) {
		return nil
	}
	diagnosis := &ChatDiagnosis{
		Facts: buildPlatformFacts(data), Inferences: []ChatInference{}, Hypotheses: []ChatHypothesis{}, MissingEvidence: []string{},
		Coverage:        evaluatePostgresLongTransactionProfile(data),
		metricConfirmed: hasPostgresLongTransactionMetric(data.Evidence),
		RootCause:       ChatRootCause{Status: "undetermined", Code: "undetermined", EvidenceIDs: []string{}},
		scenario:        DiagnosisScenarioPostgresLongTransaction,
	}
	activity := postgresEvidencePayload(data)
	if activity == nil {
		diagnosis.RootCause.Statement = "根因未定：尚未取得 PostgreSQL 历史会话现场"
		diagnosis.MissingEvidence = []string{"postgres_activity", "postgres_lock", "postgres_wait_events", "postgres_top_sql"}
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
			diagnosis.factAnchors = appendPostgresSessionAnchors(diagnosis.factAnchors, session)
		}
		diagnosis.Facts = append(diagnosis.Facts, postgresLockFacts(activity.LockEvidence)...)
		diagnosis.Facts = append(diagnosis.Facts, postgresTopSQLFacts(activity)...)
		diagnosis.Facts = append(diagnosis.Facts, postgresDBLogFacts(activity.DBLogEvidence)...)
		diagnosis.Facts = append(diagnosis.Facts, postgresApplicationLogFacts(activity.ApplicationLogEvidence)...)
	}
	diagnosis.idleTransactions = summarizePostgresIdleTransactions(activity)
	diagnosis.activeTransactions = summarizePostgresSessionsByStatus(activity, "active", true)
	classifyPostgresRootCause(diagnosis, activity)
	diagnosis.Inferences = buildPostgresPlatformInferences(diagnosis, activity)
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
		parts = append(parts, "application_name 自报为 "+session.AppName)
	}
	if session.ClientAddress != "" {
		parts = append(parts, "客户端 "+session.ClientAddress)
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

func postgresLockFacts(evidence *PostgresLockEvidenceResult) []ChatDiagnosisFact {
	if evidence == nil || evidence.Status != EvidenceStatusOK || evidence.EvidenceID == "" {
		return nil
	}
	facts := []ChatDiagnosisFact{}
	for i, edge := range evidence.Edges {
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
		facts = append(facts, ChatDiagnosisFact{
			Statement: strings.Join(parts, "；"), EvidenceID: evidence.EvidenceID, Pointer: fmt.Sprintf("/edges/%d", i),
		})
	}
	return facts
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

// postgresDBLogFacts 把慢日志/错误日志证据转为可引用事实。
// 慢日志字段保留云上原始字符串口径，不做单位换算；错误日志引用确定性分类与脱敏摘要。
func postgresDBLogFacts(evidence *PostgresDBLogEvidenceResult) []ChatDiagnosisFact {
	if evidence == nil || evidence.Status != EvidenceStatusOK || evidence.EvidenceID == "" {
		return nil
	}
	facts := []ChatDiagnosisFact{}
	for i, entry := range evidence.SlowLogs {
		if len(facts) >= 3 {
			break
		}
		parts := []string{"慢日志统计"}
		if entry.Type != "" {
			parts = append(parts, "类型 "+entry.Type)
		}
		if entry.Count != "" {
			parts = append(parts, "执行次数 "+entry.Count)
		}
		if entry.Time != "" {
			parts = append(parts, "总耗时（云上原始值）"+entry.Time)
		}
		if entry.LockTime != "" && entry.LockTime != "0" {
			parts = append(parts, "锁等待（云上原始值）"+entry.LockTime)
		}
		if entry.SQLSummary != "" {
			parts = append(parts, "脱敏 SQL 摘要 "+entry.SQLSummary)
		}
		if entry.StartTime != "" {
			parts = append(parts, "采样时间 "+entry.StartTime)
		}
		if entry.DatabaseName != "" {
			parts = append(parts, "数据库 "+entry.DatabaseName)
		}
		facts = append(facts, ChatDiagnosisFact{
			Statement: strings.Join(parts, "；"), EvidenceID: evidence.EvidenceID, Pointer: fmt.Sprintf("/slow_logs/%d", i),
		})
	}
	errorFacts := 0
	for i, entry := range evidence.ErrorLogs {
		if errorFacts >= 3 {
			break
		}
		parts := []string{"数据库错误日志"}
		if entry.Level != "" {
			parts = append(parts, "级别 "+entry.Level)
		}
		if entry.ErrorClass != "" {
			parts = append(parts, "分类 "+entry.ErrorClass)
		}
		if entry.ContentSummary != "" {
			parts = append(parts, "脱敏摘要 "+entry.ContentSummary)
		}
		if entry.Time != "" {
			parts = append(parts, "时间 "+entry.Time)
		}
		facts = append(facts, ChatDiagnosisFact{
			Statement: strings.Join(parts, "；"), EvidenceID: evidence.EvidenceID, Pointer: fmt.Sprintf("/error_logs/%d", i),
		})
		errorFacts++
	}
	return facts
}

// postgresApplicationLogFacts 把应用日志证据转为可引用事实。
// 上限与 db log 同量级（3 条）；优先 ERROR/WARN 级别条目，不足时按原顺序补齐，
// 保证诊断事实聚焦异常信号而不被 INFO 噪声淹没。
func postgresApplicationLogFacts(evidence *ApplicationLogEvidenceResult) []ChatDiagnosisFact {
	if evidence == nil || evidence.Status != EvidenceStatusOK || evidence.EvidenceID == "" {
		return nil
	}
	pick := []int{}
	for i, entry := range evidence.Entries {
		sev := strings.ToUpper(entry.Severity)
		if strings.Contains(sev, "ERROR") || strings.Contains(sev, "WARN") || strings.Contains(sev, "FATAL") {
			pick = append(pick, i)
		}
		if len(pick) >= 3 {
			break
		}
	}
	for i := range evidence.Entries {
		if len(pick) >= 3 {
			break
		}
		picked := false
		for _, j := range pick {
			if j == i {
				picked = true
				break
			}
		}
		if !picked {
			pick = append(pick, i)
		}
	}
	facts := []ChatDiagnosisFact{}
	for _, i := range pick {
		entry := evidence.Entries[i]
		parts := []string{"应用日志"}
		if entry.Service != "" {
			parts = append(parts, "服务 "+entry.Service)
		}
		if entry.Severity != "" {
			parts = append(parts, "级别 "+entry.Severity)
		}
		if entry.Timestamp != "" {
			parts = append(parts, "时间 "+entry.Timestamp)
		}
		if entry.BodySummary != "" {
			parts = append(parts, "脱敏摘要 "+entry.BodySummary)
		}
		if entry.TraceID != "" {
			parts = append(parts, "Trace ID "+entry.TraceID)
		}
		facts = append(facts, ChatDiagnosisFact{
			Statement: strings.Join(parts, "；"), EvidenceID: evidence.EvidenceID, Pointer: fmt.Sprintf("/entries/%d", i),
		})
	}
	return facts
}

func postgresLockEdges(evidence *PostgresEvidenceResult) []PostgresLockEdge {
	if evidence == nil || evidence.LockEvidence == nil {
		return nil
	}
	lock := evidence.LockEvidence
	if lock.Status != EvidenceStatusOK || lock.EvidenceID == "" || len(lock.Edges) == 0 {
		return nil
	}
	return lock.Edges
}

func appendRootCauseEvidenceID(diagnosis *ChatDiagnosis, evidenceID string) {
	if diagnosis == nil || evidenceID == "" {
		return
	}
	for _, existing := range diagnosis.RootCause.EvidenceIDs {
		if existing == evidenceID {
			return
		}
	}
	diagnosis.RootCause.EvidenceIDs = append(diagnosis.RootCause.EvidenceIDs, evidenceID)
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
		diagnosis.MissingEvidence = appendMissingEvidence(diagnosis.MissingEvidence, "postgres_lock")
		return
	}
	if lockEdges := postgresLockEdges(evidence); len(lockEdges) > 0 {
		diagnosis.RootCause.Status = "suspected"
		diagnosis.RootCause.Code = "lock_wait"
		diagnosis.RootCause.Statement = "历史会话存在锁等待及直接阻塞者；阻塞链根因仍需人工复核"
		first := lockEdges[0]
		diagnosis.RootCause.Statement = fmt.Sprintf("历史会话存在锁等待：会话 %d 被会话 %d 阻塞；阻塞链根因仍需人工复核", first.Blocked.PID, first.Blocking.PID)
		appendRootCauseEvidenceID(diagnosis, evidence.LockEvidence.EvidenceID)
		return
	}
	lockWaitWithoutEvidence := false
	for _, session := range evidence.Sessions {
		if postgresSessionHasLockWait(session) {
			// design §5.5/§6.4：锁结论必须有已留证的 blocked/blocking 关系。
			// 只有 wait_event 或原始 blocked_process_id 文本时只能作为待验证假设，
			// 不得把 lock_wait 升级为 suspected；未命中的锁假设也不覆盖其他直接证据分类。
			lockWaitWithoutEvidence = true
			diagnosis.MissingEvidence = appendMissingEvidence(diagnosis.MissingEvidence, "postgres_lock")
			break
		}
	}
	for _, session := range evidence.Sessions {
		if strings.EqualFold(session.SessionStatus, "idle in transaction") && session.TransactionExecutionTime > 0 {
			diagnosis.RootCause.Status = "confirmed"
			diagnosis.RootCause.Code = "idle_in_transaction"
			diagnosis.RootCause.Statement = "已确认历史会话存在空闲长事务；应用为何未结束事务仍未定，需结合脱敏 SQL 摘要与应用日志确认"
			if stats := diagnosis.idleTransactions; stats != nil && stats.Count > 0 {
				diagnosis.RootCause.Statement = fmt.Sprintf("已确认 %d/%d 条保留会话为空闲长事务，最长 %d 秒；应用为何未结束事务仍未定", stats.Count, stats.Total, stats.MaxSeconds)
			}
			if evidence.ApplicationLogEvidence == nil || evidence.ApplicationLogEvidence.Status != EvidenceStatusOK || len(evidence.ApplicationLogEvidence.Entries) == 0 {
				diagnosis.MissingEvidence = appendMissingEvidence(diagnosis.MissingEvidence, "application_logs")
			}
			return
		}
	}
	for _, session := range evidence.Sessions {
		if strings.EqualFold(session.SessionStatus, "active") && session.TransactionExecutionTime > 0 && !postgresSessionHasLockWait(session) {
			diagnosis.RootCause.Status = "suspected"
			diagnosis.RootCause.Code = "active_long_query"
			diagnosis.RootCause.Statement = "历史会话存在活跃长 SQL；慢因需结合 Query ID、执行计划和等待事件确认"
			return
		}
	}
	if lockWaitWithoutEvidence {
		diagnosis.RootCause.Statement = "根因未定：历史会话存在锁等待信号，但缺少已留证的 blocked/blocking 关系，不能把锁等待升级为疑似根因"
	} else {
		diagnosis.RootCause.Statement = "根因未定：历史窗口内未采到可分类的长事务会话，不能据此反推当时不存在长事务"
	}
}

func appendPostgresSessionAnchors(anchors []string, session PostgresSession) []string {
	for _, value := range []string{session.AppName, session.DatabaseName, session.QueryID, session.SQLHash, session.SQLSummary, session.ClientAddress} {
		if len(strings.TrimSpace(value)) >= 4 {
			anchors = appendUniqueString(anchors, strings.TrimSpace(value))
		}
	}
	if session.TransactionExecutionTime > 0 {
		anchors = appendUniqueString(anchors, fmt.Sprintf("%d 秒", session.TransactionExecutionTime))
		anchors = appendUniqueString(anchors, fmt.Sprintf("%d秒", session.TransactionExecutionTime))
	}
	return anchors
}

func summarizePostgresSessionsByStatus(evidence *PostgresEvidenceResult, status string, skipLockWait bool) *postgresSessionStatusFacts {
	if evidence == nil {
		return nil
	}
	out := &postgresSessionStatusFacts{Total: len(evidence.Sessions)}
	for _, session := range evidence.Sessions {
		if !strings.EqualFold(session.SessionStatus, status) || session.TransactionExecutionTime <= 0 {
			continue
		}
		if skipLockWait && postgresSessionHasLockWait(session) {
			continue
		}
		out.Count++
		if session.TransactionExecutionTime > out.MaxSeconds || (session.TransactionExecutionTime == out.MaxSeconds && (out.Sample.SessionID == 0 || session.SessionID < out.Sample.SessionID)) {
			out.MaxSeconds = session.TransactionExecutionTime
			out.Sample = session
		}
	}
	if out.Count == 0 {
		return nil
	}
	return out
}

func summarizePostgresIdleTransactions(evidence *PostgresEvidenceResult) *postgresSessionStatusFacts {
	return summarizePostgresSessionsByStatus(evidence, "idle in transaction", false)
}

func postgresIdleSampleDetails(stats *postgresSessionStatusFacts) []string {
	if stats == nil {
		return nil
	}
	sample := stats.Sample
	details := []string{}
	if sample.AppName != "" {
		if sample.DatabaseName != "" {
			details = append(details, "application_name 自报为 "+sample.AppName+"（库 "+sample.DatabaseName+"）")
		} else {
			details = append(details, "application_name 自报为 "+sample.AppName)
		}
	} else if sample.DatabaseName != "" {
		details = append(details, "库 "+sample.DatabaseName)
	}
	if sample.SQLSummary != "" {
		sql := truncateRunes(sample.SQLSummary, 48)
		if sample.QueryID != "" {
			details = append(details, "最后 SQL "+sql+"（Query ID "+sample.QueryID+"）")
		} else {
			details = append(details, "最后 SQL "+sql)
		}
	} else if sample.QueryID != "" {
		details = append(details, "Query ID "+sample.QueryID)
	} else if sample.SQLOperation != "" {
		details = append(details, "最后 SQL 操作 "+sample.SQLOperation)
	}
	return details
}

func postgresIdleFactSummary(stats *postgresSessionStatusFacts) string {
	return postgresSessionStatusFactSummary(stats, "空闲长事务")
}

func postgresSessionStatusFactSummary(stats *postgresSessionStatusFacts, label string) string {
	if stats == nil || stats.Count == 0 {
		return ""
	}
	summary := fmt.Sprintf("%d/%d 条保留会话为%s，最长 %d 秒", stats.Count, stats.Total, label, stats.MaxSeconds)
	if details := postgresIdleSampleDetails(stats); len(details) > 0 {
		summary += "；样本：" + strings.Join(details, "，")
	}
	return summary
}

// postgresTextHasConcreteFacts 校验模型文本是否至少引用一个本轮快照中的可核验
// 具体事实。Prompt 只是约束，服务端仍需 fail-closed：没有事实锚点的长事务叙述
// 不直接展示，改由包含事实的兜底模板接管。
func postgresTextHasConcreteFacts(text string, diagnosis *ChatDiagnosis) bool {
	text = strings.TrimSpace(text)
	if text == "" || diagnosis == nil {
		return false
	}
	needles := append([]string(nil), diagnosis.factAnchors...)
	if stats := diagnosis.idleTransactions; stats != nil {
		needles = append(needles,
			fmt.Sprintf("%d/%d", stats.Count, stats.Total),
			fmt.Sprintf("%d条", stats.Count),
			fmt.Sprintf("%d 条", stats.Count),
			fmt.Sprintf("%d秒", stats.MaxSeconds),
			fmt.Sprintf("%d 秒", stats.MaxSeconds),
		)
		for _, value := range []string{stats.Sample.AppName, stats.Sample.QueryID, stats.Sample.SQLSummary, stats.Sample.DatabaseName} {
			if len(strings.TrimSpace(value)) >= 4 {
				needles = append(needles, strings.TrimSpace(value))
			}
		}
	}
	lower := strings.ToLower(text)
	for _, needle := range needles {
		if needle != "" && strings.Contains(lower, strings.ToLower(needle)) {
			return true
		}
	}
	return false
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

func postgresDiagnosisSummary(diagnosis *ChatDiagnosis) string {
	if diagnosis == nil {
		return ""
	}
	switch diagnosis.RootCause.Code {
	case "idle_in_transaction":
		if facts := postgresIdleFactSummary(diagnosis.idleTransactions); facts != "" {
			return "已确认：" + facts + "；应用为何未及时提交或回滚仍未定。"
		}
		return "已确认存在空闲长事务；应用为何未及时提交或回滚仍未定，需结合 Query ID、脱敏 SQL 摘要和应用日志核对。"
	case "active_long_query":
		if facts := postgresSessionStatusFactSummary(diagnosis.activeTransactions, "活跃长事务"); facts != "" {
			return "历史会话显示：" + facts + "；SQL 为什么慢仍需结合执行计划确认。"
		}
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
const postgresLongTransactionTemplateVersion = "postgres-long-transaction.v2"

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

func postgresStatementTimeoutHint(sample PostgresSession) string {
	if strings.Contains(strings.ToLower(sample.SQLSummary), "statement_timeout") {
		return "重点确认 statement_timeout 的设置位置：是否在同一事务内执行且后续未提交/回滚"
	}
	return "同时核对 statement_timeout 等超时参数的设置位置是否会意外开启事务"
}

func postgresActiveReference(stats *postgresSessionStatusFacts) string {
	if stats == nil {
		return "目标 Query ID"
	}
	if stats.Sample.QueryID != "" {
		if stats.Sample.SQLSummary != "" {
			return "Query ID " + stats.Sample.QueryID + "（" + stats.Sample.SQLSummary + "）"
		}
		return "Query ID " + stats.Sample.QueryID
	}
	if stats.Sample.SQLSummary != "" {
		return "脱敏 SQL " + stats.Sample.SQLSummary
	}
	return "最长活跃事务"
}

func postgresDiagnosisRecommendations(diagnosis *ChatDiagnosis) []string {
	if diagnosis == nil {
		return nil
	}
	switch diagnosis.RootCause.Code {
	case "idle_in_transaction":
		if stats := diagnosis.idleTransactions; stats != nil && stats.Count > 0 {
			target := "相关应用"
			if stats.Sample.AppName != "" {
				target = "application_name 自报为「" + stats.Sample.AppName + "」的连接方"
			}
			reference := "最长空闲事务"
			if stats.Sample.QueryID != "" {
				reference = "Query ID " + stats.Sample.QueryID
				if stats.Sample.SQLSummary != "" {
					reference += "（" + stats.Sample.SQLSummary + "）"
				}
			} else if stats.Sample.SQLSummary != "" {
				reference = "脱敏 SQL " + stats.Sample.SQLSummary
			}
			return []string{
				fmt.Sprintf("在%s中核对%s所属事务边界，确认提交/回滚与连接归还路径；需要终止事务时，只生成待人工确认的处置计划。", target, reference),
				fmt.Sprintf("检查%s的连接池和事务配置：autoCommit、事务提交/回滚和连接归还路径是否异常，%s。", target, postgresStatementTimeoutHint(stats.Sample)),
				"补齐该服务真实 service.name 的应用日志后复核同事务窗口；当前不得直接认定代码缺陷或执行 kill。",
			}
		}
		return []string{"按会话 Query ID、脱敏 SQL 摘要和应用名核对提交/回滚及连接池归还路径，并补充同事务窗口的应用日志；需要终止事务时，只生成待人工确认的处置计划。"}
	case "active_long_query":
		reference := postgresActiveReference(diagnosis.activeTransactions)
		return []string{
			fmt.Sprintf("按%s核对执行计划、等待事件和资源瓶颈，不直接认定慢 SQL 的具体原因。", reference),
			"若伴随 CPU、内存、连接或 IO 饱和，先验证资源瓶颈是否为伴随因素；证据不足时不直接调整参数。",
		}
	case "lock_wait":
		if len(diagnosis.Facts) > 0 {
			for _, fact := range diagnosis.Facts {
				if strings.HasPrefix(fact.Statement, "锁阻塞关系：") {
					return []string{fact.Statement + "；核对两侧事务边界与应用调用链，不直接 kill 会话；需要处置时进入 Execution 人工确认。"}
				}
			}
		}
		return []string{"核对 blocked / blocking PID 对应事务，不直接 kill 会话；需要处置时进入 Execution 人工确认。"}
	default:
		return []string{"补齐 RDS 历史会话、等待事件和 Top SQL 证据；证据不足时不直接调整根因相关阈值或执行终止操作。"}
	}
}
