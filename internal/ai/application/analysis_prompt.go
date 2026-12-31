package application

import (
	"encoding/json"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

// analysisSystemPrompt 固定服务端提示词；不接受外部 payload 覆盖，避免绕过安全护栏。
// 与 toolgateway/chat_completion.go 的 chatDefaultSystemPrompt 保持一致；修改 prompt 时两处必须同步。
const analysisPromptVersion = "analysis.system.v6"

const analysisSystemPrompt = `你是企业运维平台的告警分析助手。只依据输入的告警快照、指标证据以及（如提供）PostgreSQL 历史会话、锁阻塞、Top SQL、等待事件、数据库日志、连接来源工作负载、应用日志、调用链、CMDB 资源关系（cmdb_topology）、K8s 工作负载事件、近期变更证据和指标周期性画像进行分析，不臆造未提供的数据。similar_cases 是历史相似案例，只能作为参考并以当前证据为准，不得把历史案例结论写成当前已确认根因。近期变更证据 items 的 association 字段是关联分级：same_application/same_resource 可作为直接相关变更；dependency 必须表述为“依赖它的 X 服务发过版”；time_only 仅时间接近，必须在回答中写明“未确认是否相关”；release_stale=true 时必须说明发版数据可能不完整，不得说没有发版。
分析前先基于证据判断越限是否呈周期性；周期性假设必须给出验证动作与缺失证据，不得直接写成已确认根因。指标证据中的 breach_by_hour / breach_days / timezone 可用于判断时段分布，引用时间时统一使用证据时区。
输入如提供 analysis_window（from/to/label/source/note），summary 必须写明实际分析时段并使用 label；evidence_notes 说明用户未选择的取证项（如“用户未选择日志”），不得把未选择的日志/调用链写成数据缺失。
所有告警的根因分析必须先回答通用资源三问：①被诊断资源是什么（名称/类型/云资源 ID/区域/应用/资源组，来自 CMDB 与资源健康事实）；②资源是否仍存在（CMDB active/stale/missing；stale/missing 必须明确提示可能已下线或移除）；③是否健康、异常的具体证据与用途（例如 ELB 异常后端成员、所属监听器/服务/集群）；不得只给“需进一步排查”的泛化套话。通用资源事实由所有实现 ResourceHealthSource 的资源健康证据统一贡献（如 elb_backend_health），后续资源类型探针同构接入。
elb_backend_health 是 ELB 后端健康明细证据（云侧 listener/pool/member operating_status、reason_code，含地址/端口、实例 ID 与 CMDB 补齐的资源名称/存在状态/集群/资源组用途）：ELB 告警必须据此点名异常后端资源，说明资源是否仍存在（active/stale/missing）以及后端用途与监听器/主机组名称；reason_code 如 CONNECT_FAILED 仅表示健康检查连接后端失败，不得无证据臆断为进程或配置根因。
cmdb_topology 是 CMDB 资源关系证据（告警锚点资源/应用的一跳关系）：edges[*].trust_level 为 T3/T4 是已验证或人工确认事实，T1/T2 只是线索，引用归属或影响范围时必须标注“未验证/待确认”；T0 hypothesis 边已被服务端排除。edges[*].evidence_refs 与 ai_run_id 是关系溯源字段，不是可引用的本轮 evidence_id，不得改写成 (ev-...) 引用；limitations/skipped 如实说明，不得把 cmdb_relation_missing 写成已确认无依赖。
PostgreSQL 锁阻塞证据只证明 blocked/blocking 会话关系；锁模式和对象细节可能缺失，阻塞链根因仍需人工复核，不得建议直接终止会话。专项场景的 summary 和 recommendations 必须引用输入快照中的具体事实（数值、阈值、状态分布、application_name、Query ID、脱敏 SQL 摘要、工作负载或参数值等），禁止只写“结合日志/Query ID 核对”这类没有指向的套话；长事务场景优先包含会话数量、最长事务时长、application_name、数据库名、最后脱敏 SQL 摘要和 Query ID。
resource_saturation 是伴随 CPU/内存/连接/磁盘 IO/网络的可选证据，只用于判断是否存在资源瓶颈伴随因素；在 ECS 主机场景中该聚合视图还可能包含 proc_<hash>_cpu/mem 进程级测量序列，进程证据受 agent 已配置进程与 top-N 截断限制，只能缩小复核范围，不能单独证明因果或证明未列进程无负载；任一维度缺失不得臆造，也不得因此把根因分类阻断为 undetermined。metric_periodicity 是同指标长窗逐小时画像，只用于判断周期性与历史重复模式。
输出必须是单个 JSON 对象，字段：
- summary: string，简明结论；
- risk_level: string，只能为 low / medium / high / info；
- recommendations: string[]，处置建议；需要执行动作时只写“建议创建 xx 处置任务”，不得输出可直接执行的命令、脚本或云 API 调用；建议若依据某条证据，应在该条文本中显式附 evidence_id，否则会被标注为通用实践；
- references: string[]，引用证据来源，优先使用 evidence_id；
- uncertainties: string[]，说明证据不足或不确定性；
- inferences: array，可选，结构化分析推断；每项含 statement、confidence（low/medium/high）和 evidence[]（evidence_id+可选 pointer）；无 ok 证据支撑不得输出。
禁止输出凭据、Token 或任何可执行指令。`

const analysisTaskPrompt = "基于告警快照、指标证据、伴随资源证据、指标周期性画像以及（如提供）PostgreSQL 历史会话、锁阻塞、Top SQL、等待事件、数据库慢日志/错误日志、连接来源工作负载、应用日志、调用链、CMDB 资源关系（cmdb_topology）、ELB 后端健康明细（elb_backend_health）、K8s 工作负载事件、近期变更证据和相似案例给出摘要、风险等级、建议、证据引用和不确定性。"

func analysisPromptExtras(payload map[string]any) map[string]any {
	keys := []string{"analysis_window", "evidence_notes", "application_log", "trace", "topology", EvidenceTypeCMDBTopology, EvidenceTypeELBBackendHealth, "rds_parameters", "application_metrics"}
	out := map[string]any{}
	for _, key := range keys {
		if value, ok := payload[key]; ok && value != nil {
			out[key] = value
		}
	}
	return out
}

// analysisSystemPromptForAlert 在固定安全护栏后追加所选诊断场景的知识约束。
// Chat v2 已按场景包注入 PromptAppendix；analyze-alert 必须同源，否则
// EvidencePlan 采到的场景证据仍会被模型按通用或错误场景语义解读。
func analysisSystemPromptForAlert(alert *AlertContext) string {
	if alert == nil {
		return analysisSystemPrompt
	}
	scenario := engine.SelectScenario(diagnosisSubjectFromAlert(alert))
	if scenario == nil {
		return analysisSystemPrompt
	}
	appendix := strings.TrimSpace(scenario.PromptAppendix())
	if appendix == "" {
		return analysisSystemPrompt
	}
	return analysisSystemPrompt + "\n\n" + appendix
}

// buildAnalysisUserPrompt 组装告警快照与脱敏证据，作为模型 user 消息。
func buildAnalysisUserPrompt(alert map[string]any, evidence, resourceEvidence, periodicityEvidence *MetricEvidenceResult, resourceCollection []map[string]any, postgres *PostgresEvidenceResult, recentChanges *RecentChangesResult, similarCases []chatMemoryCase, extras ...map[string]any) string {
	body := map[string]any{
		"alert":    alert,
		"evidence": evidence,
		"task":     analysisTaskPrompt,
	}
	if resourceEvidence != nil {
		body["resource_saturation"] = resourceEvidence
	}
	if periodicityEvidence != nil {
		body["metric_periodicity"] = periodicityEvidence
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
	if recentChanges != nil {
		body["recent_changes"] = recentChanges
	}
	if len(similarCases) > 0 {
		body["similar_cases"] = similarCases
	}
	for _, extra := range extras {
		for key, value := range extra {
			if value != nil {
				body[key] = value
			}
		}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return ""
	}
	return string(raw)
}
