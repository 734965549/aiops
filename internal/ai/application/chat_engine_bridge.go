package application

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

// 新引擎生产接线的桥接层（adr 决策 7 灰度迁移期）：
// 注册表执行器仍是工具权限校验与取数的唯一实现，桥接只负责
// 协议翻译（NativeToolCall <-> 执行器参数）与结果收割（观测 -> 工具结果）。
// 场景专用字段删除后桥接随旧上下文一起退役（阶段 6）。

// engineToolExecutor 实现 engine.ToolExecutor：把调用转派给注册表执行器。
// data 是本轮共享上下文——执行器经 appendToolResult 向其追加观测与证据信封；
// 桥接从观测增量收割本次调用的结果内容。
type engineToolExecutor struct {
	svc     *ChatService
	userID  string
	session *domain.Session
	data    *chatContextData
}

// Execute 执行一次原生工具调用：查注册表 -> 解析参数 -> 调用执行器 ->
// 收割新增观测转为工具结果。权限拒绝不是错误——按既有语义以
// denied 观测内容回填模型（与文本协议循环一致）。
func (x *engineToolExecutor) Execute(ctx context.Context, call toolgateway.NativeToolCall) (toolgateway.NativeToolResult, error) {
	result := toolgateway.NativeToolResult{CallID: call.CallID}
	spec, ok := lookupChatTool(call.Name)
	if !ok && x.svc.executionProposeEnabled() {
		// 批次 L5h：唯一的写入口 execution.tasks.propose 在独立注册表，且仅在提议端口装配时可达。
		spec, ok = lookupChatProposalTool(call.Name)
	}
	if !ok {
		// 未注册工具（含执行类）按拒绝观测落账——模型尝试执行类工具的
		// 安全审计面与 legacy 循环一致（批次 4.2 审计连续性）。
		x.svc.appendToolResult(ctx, x.userID, x.session.SessionID, "", x.data, ChatObservation{
			ToolCode: call.Name, Allowed: false, Status: "denied",
			Reason:  "tool is not allowed in agent loop",
			Summary: "工具不在只读白名单，已拒绝",
		})
		result.Content = toolResultContent(call.Name, false, "tool is not allowed in agent loop", nil)
		return result, nil
	}
	params := map[string]any{}
	if trimmed := strings.TrimSpace(call.ArgumentsJSON); trimmed != "" {
		// 参数解析失败按空参数继续——执行器内部有缺省回退；
		// Schema 校验在注册表规格补全后前置（决策 3 验收项）。
		_ = json.Unmarshal([]byte(trimmed), &params)
	}
	// 参数溯源校验（P1-5，验收 9.30.8）：受约束工具的参数值必须可溯源到
	// 本次会话已落库证据，证据外的 pid/时间/工作负载与非白名单关键字一律拒绝。
	// 拒绝产出 denied 观测（审计经 appendToolResult 自动落账），不中断循环。
	if denial := validateToolProvenance(call.Name, params, x.data); denial != "" {
		x.svc.appendToolResult(ctx, x.userID, x.session.SessionID, "", x.data, ChatObservation{
			ToolCode: call.Name, Allowed: false, Status: "denied",
			Reason:  "parameter provenance rejected: " + denial,
			Summary: "参数未通过溯源校验，已拒绝",
		})
		result.Content = toolResultContent(call.Name, false, "parameter provenance rejected: "+denial, nil)
		return result, nil
	}
	before := len(x.data.Observations)
	spec.Execute(x.svc, ctx, x.userID, x.session, x.data, params)
	if len(x.data.Observations) == before {
		result.Content = toolResultContent(call.Name, false, "executor produced no observation", nil)
		return result, nil
	}
	obs := x.data.Observations[len(x.data.Observations)-1]
	return toolgateway.NativeToolResult{
		CallID:  call.CallID,
		Content: toolResultContentWithStatus(call.Name, obs.Allowed, obs.Status, obs.Reason, obs.Data),
	}, nil
}

// toolResultContent 把观测结果序列化为模型可读的工具结果文本。
// 失败/拒绝观测包含 status 与 reason，模型据此在回答中如实说明缺失证据。
func toolResultContent(toolCode string, allowed bool, reason string, data map[string]any) string {
	return toolResultContentWithStatus(toolCode, allowed, "", reason, data)
}

// toolResultContentWithStatus 在非 ok 状态时额外携带 status：allowed=true 但参数非法/被拒/配额耗尽的调用
// （invalid_argument/rejected/quota_exceeded/skipped）此前只有 reason，模型无法可靠区分"成功"与"业务失败"。
func toolResultContentWithStatus(toolCode string, allowed bool, status, reason string, data map[string]any) string {
	payload := map[string]any{"tool": toolCode, "allowed": allowed}
	if status != "" && status != EvidenceStatusOK {
		payload["status"] = status
	}
	if reason != "" {
		payload["reason"] = reason
	}
	if len(data) > 0 {
		payload["data"] = data
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return `{"tool":"` + toolCode + `","error":"serialization failed"}`
	}
	return string(raw)
}

// engineEvidenceSink 实现 engine.EvidenceSink：证据落库沿用 chatContextData
// 已登记的信封集合——生产路径的信封在生产点已写入 data.EvidenceItems，
// 落库由收尾阶段的既有链路（evidenceAuditEntries/linkEvidenceBestEffort）承担，
// 因此本 sink 只做幂等计数，不重复写库（决策 2：不新建并行证据账本）。
type engineEvidenceSink struct{}

func (engineEvidenceSink) Record(context.Context, engine.Evidence) error { return nil }

// nativeToolSpecs 返回下发模型的 tools 清单：只读注册表 + （提议端口装配时）唯一的提议工具。
func (s *ChatService) nativeToolSpecs() []toolgateway.NativeToolSpec {
	specs := nativeToolSpecsFromRegistry()
	if s.executionProposeEnabled() {
		specs = append(specs, nativeProposalToolSpecs()...)
	}
	return specs
}

// nativeProposalToolSpecs 翻译提议注册表（批次 L5h，当前仅 execution.tasks.propose）。
func nativeProposalToolSpecs() []toolgateway.NativeToolSpec {
	registry := buildChatProposalRegistry()
	out := make([]toolgateway.NativeToolSpec, 0, len(registry))
	for code := range registry {
		out = append(out, toolgateway.NativeToolSpec{
			Name:           code,
			Description:    chatToolDescriptions[code],
			ParametersJSON: chatToolParametersSchema[code],
		})
	}
	return out
}

// nativeToolSpecsFromRegistry 把只读注册表规格翻译为下发模型的 tools 定义。
// 描述与参数 Schema 按工具登记；执行类工具永不出现在只读注册表（决策 3 安全边界）——
// 批次 L5h 起唯一的提议类写入口位于独立的 buildChatProposalRegistry，不混入本清单。
func nativeToolSpecsFromRegistry() []toolgateway.NativeToolSpec {
	registry := buildChatToolRegistry()
	out := make([]toolgateway.NativeToolSpec, 0, len(registry))
	for code, spec := range registry {
		out = append(out, toolgateway.NativeToolSpec{
			Name:           code,
			Description:    chatToolDescriptions[code],
			ParametersJSON: chatToolParametersSchema[code],
		})
		_ = spec
	}
	return out
}

// chatToolDescriptions 是模型可见的工具用途说明（只读工具与批次 L5h 提议工具）。
var chatToolDescriptions = map[string]string{
	chatToolAlarmAnalyze:        "读取当前告警快照与上下文",
	chatToolMetricsQuery:        "查询资源指标曲线与越限统计",
	chatToolPostgresActivity:    "查询 PostgreSQL 会话活动快照",
	chatToolAlertRulesList:      "列出告警规则配置",
	chatToolAlertRulesHealth:    "查询告警规则健康度",
	chatToolRDSBackupQuery:      "查询 RDS 备份信息",
	chatToolAccountsList:        "列出云账号清单",
	chatToolResourceAnalyze:     "读取资源上下文与关联信息",
	chatToolResourcesList:       "查询云资源清单",
	chatToolAssetsGet:           "读取 CMDB 应用/资源详情（含非云资源）",
	chatToolRunbooksList:        "列出可提议的 Runbook 处置模板（含步骤与参数 Schema；告警会话优先给出匹配推荐）",
	chatToolExecutionPropose:    "基于 Runbook 模板提议一个待人工确认的执行任务（不会自动执行；仅在用户明确要求生成执行计划时调用）",
	chatToolChangesList:         "浏览变更单（应用/关键词/状态/风险/时间窗过滤，无溯源约束）",
	chatToolLogsSearch:          "自由检索日志（服务/关键词/级别/时间窗，区别于 logs.query 锚点补查）",
	chatToolTracesSearch:        "自由检索链路（服务/操作/trace_id/时延/时间窗，区别于 trace.query 锚点补查）",
	chatToolTopologyGet:         "读取服务依赖拓扑快照（节点/边摘要，体积硬顶截断）",
	chatToolCMDBTopologyGet:     "读取 CMDB 资源关系拓扑（T1+ 一跳依赖，按资源/应用锚点）",
	chatToolAlertClusterAnalyze: "聚合窗口内相关告警并计算 CMDB 拓扑爆炸半径（确定性候选，不调用模型；缺省锚定当前告警）",
	chatToolSessionLifecycle:    "按 pid 重查 PostgreSQL 会话生命周期明细（pid 必须取自已有证据）",
	chatToolDBLogQuery:          "按时间锚点 ±窗口重查数据库慢日志与错误日志（窗口最大 10 分钟）",
	chatToolWorkloadResolve:     "为指定 pid 重新解析连接来源工作负载（服务端内存匹配，IP 不落库）",
	chatToolTraceQuery:          "按工作负载与时间锚点查询调用链 db span（workload 必须来自 workload_resolution 证据）",
	chatToolLogsQuery:           "按工作负载与时间锚点查询应用日志（关键字仅可取场景白名单值）",
	chatToolChangesQuery:        "查询锚点前 24h 窗口内的应用变更",
	chatToolRDSParametersQuery:  "查询 RDS 实例当前生效的参数配置（log_disconnections/超时等参数名仅可取白名单值）",
	chatToolAppMetricsQuery:     "按工作负载查询应用指标（连接池 hikaricp/druid、JVM 线程；指标名仅可取白名单值，workload 必须来自 workload_resolution 证据）",
}

// chatToolParametersSchema 是工具参数的 JSON Schema（决策 3：平台只校验参数 Schema）。
var chatToolParametersSchema = map[string]string{
	chatToolMetricsQuery:        `{"type":"object","properties":{"namespace":{"type":"string"},"metric":{"type":"string"},"resource_id":{"type":"string"}}}`,
	chatToolPostgresActivity:    `{"type":"object","properties":{"resource_id":{"type":"string"}}}`,
	chatToolAlertRulesList:      `{"type":"object","properties":{"resource_id":{"type":"string"}}}`,
	chatToolResourcesList:       `{"type":"object","properties":{"resource_type":{"type":"string"}}}`,
	chatToolAssetsGet:           `{"type":"object","properties":{"asset_id":{"type":"string"},"keyword":{"type":"string"},"limit":{"type":"integer"}}}`,
	chatToolRunbooksList:        `{"type":"object","properties":{"keyword":{"type":"string"},"limit":{"type":"integer"}}}`,
	chatToolExecutionPropose:    `{"type":"object","additionalProperties":false,"required":["runbook_template_id","reason"],"properties":{"runbook_template_id":{"type":"string"},"parameters":{"type":"object","additionalProperties":{"type":"object"}},"medium_id":{"type":"string"},"dry_run":{"type":"boolean"},"name":{"type":"string"},"reason":{"type":"string"}}}`,
	chatToolChangesList:         `{"type":"object","properties":{"application_id":{"type":"string"},"keyword":{"type":"string"},"status":{"type":"string"},"risk_level":{"type":"string"},"change_type":{"type":"string"},"days":{"type":"integer"},"limit":{"type":"integer"}}}`,
	chatToolLogsSearch:          `{"type":"object","properties":{"account_id":{"type":"string"},"service":{"type":"string"},"keyword":{"type":"string"},"trace_id":{"type":"string"},"min_severity":{"type":"string"},"minutes":{"type":"integer"},"limit":{"type":"integer"}}}`,
	chatToolTracesSearch:        `{"type":"object","properties":{"account_id":{"type":"string"},"service":{"type":"string"},"operation":{"type":"string"},"trace_id":{"type":"string"},"error_only":{"type":"boolean"},"min_latency_ms":{"type":"integer"},"minutes":{"type":"integer"},"limit":{"type":"integer"}}}`,
	chatToolTopologyGet:         `{"type":"object","properties":{"account_id":{"type":"string"},"application_id":{"type":"string"},"minutes":{"type":"integer"}}}`,
	chatToolCMDBTopologyGet:     `{"type":"object","properties":{"resource_id":{"type":"string"},"cloud_resource_id":{"type":"string"},"account_id":{"type":"string"},"region":{"type":"string"},"cloud_resource_type":{"type":"string"},"application_id":{"type":"string"},"max_nodes":{"type":"integer"},"max_edges":{"type":"integer"}}}`,
	chatToolAlertClusterAnalyze: `{"type":"object","properties":{"alert_id":{"type":"string"},"window_minutes":{"type":"integer"},"max_alerts":{"type":"integer"}}}`,
	chatToolSessionLifecycle:    `{"type":"object","required":["pids","evidence_id"],"properties":{"pids":{"type":"array","items":{"type":"integer"}},"evidence_id":{"type":"string"}}}`,
	chatToolDBLogQuery:          `{"type":"object","required":["anchor_time","evidence_id"],"properties":{"anchor_time":{"type":"integer"},"window_seconds":{"type":"integer"},"evidence_id":{"type":"string"}}}`,
	chatToolWorkloadResolve:     `{"type":"object","required":["pids","evidence_id"],"properties":{"pids":{"type":"array","items":{"type":"integer"}},"evidence_id":{"type":"string"}}}`,
	chatToolTraceQuery:          `{"type":"object","required":["workload","anchor_time","evidence_id"],"properties":{"workload":{"type":"object","required":["name"],"properties":{"cluster":{"type":"string"},"namespace":{"type":"string"},"name":{"type":"string"}}},"anchor_time":{"type":"integer"},"window_seconds":{"type":"integer"},"evidence_id":{"type":"string"}}}`,
	chatToolLogsQuery:           `{"type":"object","required":["workload","anchor_time","evidence_id"],"properties":{"workload":{"type":"object","required":["name"],"properties":{"cluster":{"type":"string"},"namespace":{"type":"string"},"name":{"type":"string"}}},"anchor_time":{"type":"integer"},"window_seconds":{"type":"integer"},"keywords":{"type":"array","items":{"type":"string"}},"min_severity":{"type":"string"},"evidence_id":{"type":"string"}}}`,
	chatToolChangesQuery:        `{"type":"object","required":["anchor_time","evidence_id"],"properties":{"anchor_time":{"type":"integer"},"evidence_id":{"type":"string"},"workload":{"type":"object","properties":{"cluster":{"type":"string"},"namespace":{"type":"string"},"name":{"type":"string"}}}}}`,
	chatToolRDSParametersQuery:  `{"type":"object","properties":{"instance_id":{"type":"string"},"names":{"type":"array","items":{"type":"string"}}}}`,
	chatToolAppMetricsQuery:     `{"type":"object","required":["workload","metric","evidence_id"],"properties":{"workload":{"type":"object","required":["name"],"properties":{"cluster":{"type":"string"},"namespace":{"type":"string"},"name":{"type":"string"}}},"metric":{"type":"string"},"window_seconds":{"type":"integer"},"anchor_time":{"type":"integer"},"aggregator":{"type":"string"},"evidence_id":{"type":"string"}}}`,
}
