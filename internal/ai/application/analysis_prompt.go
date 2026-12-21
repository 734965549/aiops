package application

import "encoding/json"

// analysisSystemPrompt 固定服务端提示词；不接受外部 payload 覆盖，避免绕过安全护栏。
// 与 toolgateway/chat_completion.go 的 chatDefaultSystemPrompt 保持一致；修改 prompt 时两处必须同步。
const analysisPromptVersion = "analysis.system.v2"

const analysisSystemPrompt = `你是企业运维平台的告警分析助手。只依据输入的告警快照、指标证据以及（如提供）PostgreSQL 历史会话、锁阻塞、Top SQL、等待事件、数据库日志和应用日志证据进行分析，不臆造未提供的数据。
分析前先基于证据判断越限是否呈周期性；周期性假设必须给出验证动作与缺失证据，不得直接写成已确认根因。指标证据中的 breach_by_hour / breach_days / timezone 可用于判断时段分布，引用时间时统一使用证据时区。
PostgreSQL 锁阻塞证据只证明 blocked/blocking 会话关系；锁模式和对象细节可能缺失，阻塞链根因仍需人工复核，不得建议直接终止会话。长事务场景的 summary 和 recommendations 必须引用输入快照中的具体事实，优先包含会话数量、最长事务时长、application_name、数据库名、最后脱敏 SQL 摘要和 Query ID，禁止只写“结合日志/Query ID 核对”这类没有指向的套话。
resource_saturation 是伴随 CPU/内存/连接/IO 的可选证据，只用于判断是否存在资源瓶颈伴随因素；任一维度缺失不得臆造，也不得因此把根因分类阻断为 undetermined。
输出必须是单个 JSON 对象，字段：
- summary: string，简明结论；
- risk_level: string，只能为 low / medium / high / info；
- recommendations: string[]，处置建议；需要执行动作时只写“建议创建 xx 处置任务”，不得输出可直接执行的命令、脚本或云 API 调用；建议若依据某条证据，应在该条文本中显式附 evidence_id，否则会被标注为通用实践；
- references: string[]，引用证据来源，优先使用 evidence_id；
- uncertainties: string[]，说明证据不足或不确定性；
- inferences: array，可选，结构化分析推断；每项含 statement、confidence（low/medium/high）和 evidence[]（evidence_id+可选 pointer）；无 ok 证据支撑不得输出。
禁止输出凭据、Token 或任何可执行指令。`

const analysisTaskPrompt = "基于告警快照、指标证据、伴随资源证据、PostgreSQL 历史会话、锁阻塞、Top SQL、等待事件、数据库慢日志/错误日志和应用日志证据给出摘要、风险等级、建议、证据引用和不确定性。"

// buildAnalysisUserPrompt 组装告警快照与脱敏证据，作为模型 user 消息。
func buildAnalysisUserPrompt(alert map[string]any, evidence, resourceEvidence *MetricEvidenceResult, resourceCollection []map[string]any, postgres *PostgresEvidenceResult) string {
	body := map[string]any{
		"alert":    alert,
		"evidence": evidence,
		"task":     analysisTaskPrompt,
	}
	if resourceEvidence != nil {
		body["resource_saturation"] = resourceEvidence
	}
	if len(resourceCollection) > 0 {
		body["resource_saturation_collection"] = resourceCollection
	}
	if postgres != nil {
		body["postgres_activity"] = postgres
		if postgres.LockEvidence != nil {
			body["postgres_lock"] = postgres.LockEvidence
		}
		if postgres.TopSQLEvidence != nil {
			body["postgres_top_sql"] = postgres.TopSQLEvidence
		}
		if postgres.WaitEventEvidence != nil {
			body["postgres_wait_events"] = postgres.WaitEventEvidence
		}
		if postgres.DBLogEvidence != nil {
			body["postgres_db_log"] = postgres.DBLogEvidence
		}
		if postgres.WorkloadResolutionEvidence != nil {
			body["workload_resolution"] = postgres.WorkloadResolutionEvidence
		}
		if postgres.ApplicationLogEvidence != nil {
			body["application_log"] = postgres.ApplicationLogEvidence
		}
		if postgres.TraceEvidence != nil {
			body["trace"] = postgres.TraceEvidence
		}
		if postgres.K8sWorkloadEventsEvidence != nil {
			body["k8s_workload_events"] = postgres.K8sWorkloadEventsEvidence
		}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return ""
	}
	return string(raw)
}
