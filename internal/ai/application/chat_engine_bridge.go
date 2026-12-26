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
		// 参数不是合法 JSON 对象时返回 invalid_argument 让模型重试，不能按空参数继续取数。
		if err := json.Unmarshal([]byte(trimmed), &params); err != nil || params == nil {
			reason := "invalid tool arguments JSON"
			x.svc.appendToolResult(ctx, x.userID, x.session.SessionID, "", x.data, ChatObservation{
				ToolCode: call.Name, Allowed: true, Status: chatObservationStatusInvalidArgument,
				Reason: reason, Summary: "工具参数不是合法 JSON，已拒绝执行",
			})
			result.Content = toolResultContentWithStatus(call.Name, true, chatObservationStatusInvalidArgument, reason, nil)
			return result, nil
		}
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
	chatToolResourceAnalyze:     "读取资源上下文与关联信息（可传 resource_id 切换分析资源）",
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
// 每个字段声明与 chat_tool_params_*.go 的参数结构体 json 标签保持一致，
// 由 chat_tool_schema_test.go 的逐工具一致性测试钉扎；新增工具必须同步登记。
var chatToolParametersSchema = map[string]string{
	chatToolAlarmAnalyze:    `{"type":"object","properties":{}}`,
	chatToolAccountsList:    `{"type":"object","properties":{}}`,
	chatToolResourceAnalyze: `{
  "type":"object",
  "properties":{
    "resource_id":{"type":"string","description":"可选 CMDB 资源业务 ID 或云资源 ID；缺省使用当前会话资源上下文；服务端经 AssetReader.GetForAnalysis 校验数据范围"}
  }
}`,
	chatToolMetricsQuery: `{
  "type":"object",
  "properties":{
    "account_id":{"type":"string","description":"集成账号业务 ID，取值来自 accounts.list 或告警/资源上下文推导；≤128 字符"},
    "region":{"type":"string","description":"云区域，如 cn-north-4；来自账号区域、告警或资源上下文；≤128 字符"},
    "project_id":{"type":"string","description":"项目 ID，来自告警标签或账号配置；≤128 字符"},
    "namespace":{"type":"string","description":"CES 命名空间，如 SYS.RDS；缺省回退告警 ces_namespace 或资源推导"},
    "metric":{"type":"string","description":"指标代码，如 rds001_cpu_util；缺省取告警 metric_name，SYS.RDS 通用别名由服务端归一化；≤128 字符"},
    "resource_id":{"type":"string","description":"CMDB 资源业务 ID；服务端经 AssetReader.GetForAnalysis 校验数据范围后推导 account_id/region/namespace/dimensions"},
    "dimensions":{"type":"object","additionalProperties":{"type":"string"},"description":"CES 维度键值对象，如 {rds_cluster_id: cluster-1}；提供时替换推导维度；与 resource_id 指向不同对象时返回 invalid_argument"},
    "from":{"type":"integer","description":"Unix 秒；与 to 必须同时提供或同时省略；缺省使用平台统一 analysis_window；最长 30 天"},
    "to":{"type":"integer","description":"Unix 秒；与 from 必须同时提供或同时省略；结束时间"},
    "period":{"type":"integer","description":"聚合粒度，单位秒；默认 300，最小 10；窗口超过 7 天时不得小于 3600；最多 1440 点"},
    "aggregator":{"type":"string","description":"聚合方式：average/max/min/sum/variance；缺省沿用告警注解 ces_filter"}
  }
}`,
	chatToolPostgresActivity: `{
  "type":"object",
  "properties":{
    "from":{"type":"integer","description":"Unix 秒；与 to 必须同时提供或同时省略；缺省取告警证据窗口，最长 7 天"},
    "to":{"type":"integer","description":"Unix 秒；与 from 必须同时提供或同时省略"},
    "limit":{"type":"integer","description":"返回会话/记录条数上限；≤0 时使用服务端默认值"}
  }
}`,
	chatToolAlertRulesList: `{
  "type":"object",
  "properties":{
    "account_id":{"type":"string","description":"集成账号业务 ID；缺省回退告警标签或资源上下文；≤128 字符"},
    "region":{"type":"string","description":"云区域，如 cn-north-4；缺省回退告警标签或资源上下文；≤128 字符"},
    "namespace":{"type":"string","description":"CES 命名空间（必填，可回退告警 ces_namespace 或资源推导），如 SYS.RDS"},
    "keyword":{"type":"string","description":"按规则名/描述过滤；≤100 字符"},
    "limit":{"type":"integer","description":"返回规则条数上限；默认 50，最大 50"}
  }
}`,
	chatToolAlertRulesHealth: `{
  "type":"object",
  "properties":{
    "account_id":{"type":"string","description":"集成账号业务 ID；缺省回退告警标签或资源上下文；≤128 字符"},
    "region":{"type":"string","description":"云区域；缺省回退告警标签或资源上下文；≤128 字符"},
    "namespace":{"type":"string","description":"CES 命名空间（必填，可回退告警 ces_namespace 或资源推导），如 SYS.RDS"},
    "keyword":{"type":"string","description":"按规则名/描述过滤；≤100 字符"},
    "limit":{"type":"integer","description":"规则条数上限；默认 10，最大 20"},
    "from":{"type":"integer","description":"Unix 秒；与 to 必须同时提供或同时省略；缺省最近 30 天"},
    "to":{"type":"integer","description":"Unix 秒；与 from 必须同时提供或同时省略；缺省当前时间"},
    "period":{"type":"integer","description":"聚合粒度，单位秒；默认 3600；窗口超过 7 天时不得小于 3600"},
    "aggregator":{"type":"string","description":"聚合方式：max/average/avg/min/sum/variance；默认 max"}
  }
}`,
	chatToolRDSBackupQuery: `{
  "type":"object",
  "properties":{
    "account_id":{"type":"string","description":"集成账号业务 ID；缺省回退告警标签或资源上下文；≤128 字符"},
    "region":{"type":"string","description":"云区域；缺省回退告警标签或资源上下文；≤128 字符"},
    "project_id":{"type":"string","description":"项目 ID；缺省由账号配置与 region 解析；≤128 字符"},
    "instance_id":{"type":"string","description":"RDS 实例 ID；≤128 字符；缺省依次取告警/资源标签 rds_instance_id、rds_cluster_id、cloud_resource_id"},
    "days":{"type":"integer","description":"最近备份记录回看天数；默认 7，最大 30"},
    "limit":{"type":"integer","description":"最近备份记录条数；默认 10，最大 20"}
  }
}`,
	chatToolRDSParametersQuery: `{
  "type":"object",
  "properties":{
    "account_id":{"type":"string","description":"集成账号业务 ID；缺省回退告警标签或资源上下文；≤128 字符"},
    "region":{"type":"string","description":"云区域；缺省回退告警标签或资源上下文；≤128 字符"},
    "project_id":{"type":"string","description":"项目 ID；缺省由告警标签或资源标签推导；≤128 字符"},
    "instance_id":{"type":"string","description":"RDS 实例 ID；缺省优先取告警/资源标签 rds_instance_id、rds_cluster_id，再取 cloud_resource_id"},
    "names":{"type":"array","items":{"type":"string"},"description":"参数名数组，仅可取白名单（log_connections/log_disconnections/log_min_messages/log_min_duration_statement/log_line_prefix/idle_in_transaction_session_timeout/idle_session_timeout/statement_timeout/lock_timeout/max_connections）；缺省取全集"}
  }
}`,
	chatToolResourcesList: `{
  "type":"object",
  "properties":{
    "account_id":{"type":"string","description":"集成账号业务 ID（必填，可回退当前资源上下文）；≤128 字符"},
    "resource_type":{"type":"string","description":"云资源类型，小写，如 rds/ecs/dcs"},
    "region":{"type":"string","description":"云区域；≤128 字符"},
    "keyword":{"type":"string","description":"按名称/云资源 ID/类型/区域过滤；≤100 字符"},
    "limit":{"type":"integer","description":"返回资源条数上限；默认 20，最大 50"}
  }
}`,
	chatToolAssetsGet: `{
  "type":"object",
  "properties":{
    "asset_id":{"type":"string","description":"CMDB 应用或资源业务 ID（与 keyword 二选一）；≤128 字符"},
    "keyword":{"type":"string","description":"按名称模糊匹配应用与资源（与 asset_id 二选一）；≤100 字符"},
    "limit":{"type":"integer","description":"keyword 模式命中上限；默认 5，最大 10"}
  }
}`,
	chatToolChangesList: `{
  "type":"object",
  "properties":{
    "application_id":{"type":"string","description":"应用业务 ID 过滤（可选）；≤128 字符"},
    "keyword":{"type":"string","description":"标题/描述模糊匹配；≤100 字符"},
    "status":{"type":"string","description":"状态枚举过滤：draft/pending_approval/approved/scheduled/releasing/verifying/done/rolled_back/cancelled"},
    "risk_level":{"type":"string","description":"风险等级枚举过滤：low/medium/high/critical"},
    "change_type":{"type":"string","description":"变更类型枚举过滤：normal/standard/emergency"},
    "days":{"type":"integer","description":"回看窗口天数；默认 7，最大 30；按创建/计划/完成时间重叠判定；与 from/to 二选一"},
    "from":{"type":"integer","description":"Unix 秒；与 to 必须同时提供或同时省略；与 days 二选一；缺省使用分析窗口（起点提前 24 小时）；最长 30 天"},
    "to":{"type":"integer","description":"Unix 秒；与 from 必须同时提供或同时省略；结束时间"},
    "limit":{"type":"integer","description":"返回条数上限；默认 10，最大 20"}
  }
}`,
	chatToolLogsSearch: `{
  "type":"object",
  "properties":{
    "account_id":{"type":"string","description":"集成账号业务 ID；缺省回退资源上下文；≤128 字符"},
    "service":{"type":"string","description":"日志服务/流名称过滤；≤100 字符"},
    "keyword":{"type":"string","description":"日志内容模糊匹配；≤100 字符"},
    "trace_id":{"type":"string","description":"按链路 ID 精确过滤；≤128 字符"},
    "min_severity":{"type":"string","description":"最低级别：TRACE/DEBUG/INFO/WARN/ERROR/FATAL（大小写不敏感）"},
    "minutes":{"type":"integer","description":"回看窗口分钟数；默认 60，最大 1440；与 from/to 二选一"},
    "from":{"type":"integer","description":"Unix 秒；与 to 必须同时提供或同时省略；与 minutes 二选一；缺省使用统一分析窗口；最长 30 天"},
    "to":{"type":"integer","description":"Unix 秒；与 from 必须同时提供或同时省略；结束时间"},
    "limit":{"type":"integer","description":"返回条数上限；默认 10，最大 20"}
  }
}`,
	chatToolTracesSearch: `{
  "type":"object",
  "properties":{
    "account_id":{"type":"string","description":"集成账号业务 ID；缺省回退资源上下文；≤128 字符"},
    "service":{"type":"string","description":"服务名过滤；≤100 字符"},
    "operation":{"type":"string","description":"操作/接口名过滤；≤100 字符"},
    "trace_id":{"type":"string","description":"按链路 ID 精确过滤；≤128 字符"},
    "error_only":{"type":"boolean","description":"仅返回错误链路；默认 false"},
    "min_latency_ms":{"type":"integer","description":"最低时延毫秒过滤；≥0"},
    "minutes":{"type":"integer","description":"回看窗口分钟数；默认 60，最大 1440；与 from/to 二选一"},
    "from":{"type":"integer","description":"Unix 秒；与 to 必须同时提供或同时省略；与 minutes 二选一；缺省使用统一分析窗口；最长 30 天"},
    "to":{"type":"integer","description":"Unix 秒；与 from 必须同时提供或同时省略；结束时间"},
    "limit":{"type":"integer","description":"返回条数上限；默认 10，最大 20"}
  }
}`,
	chatToolTopologyGet: `{
  "type":"object",
  "properties":{
    "account_id":{"type":"string","description":"集成账号业务 ID；缺省回退资源上下文；≤128 字符"},
    "application_id":{"type":"string","description":"限定单应用拓扑；≤128 字符"},
    "minutes":{"type":"integer","description":"回看窗口分钟数；默认 60，最大 1440；与 from/to 二选一"},
    "from":{"type":"integer","description":"Unix 秒；与 to 必须同时提供或同时省略；与 minutes 二选一；缺省使用统一分析窗口；最长 30 天"},
    "to":{"type":"integer","description":"Unix 秒；与 from 必须同时提供或同时省略；结束时间"}
  }
}`,
	chatToolCMDBTopologyGet: `{
  "type":"object",
  "properties":{
    "resource_id":{"type":"string","description":"CMDB 资源业务 ID；缺省回退当前资源上下文"},
    "cloud_resource_id":{"type":"string","description":"云资源 ID；缺省回退当前资源上下文"},
    "account_id":{"type":"string","description":"集成账号 ID；缺省回退当前资源上下文"},
    "region":{"type":"string","description":"云区域；缺省回退当前资源上下文"},
    "cloud_resource_type":{"type":"string","description":"云资源类型，小写；缺省回退当前资源上下文"},
    "application_id":{"type":"string","description":"业务应用业务 ID 锚点；缺省回退当前资源上下文"},
    "max_nodes":{"type":"integer","description":"返回节点上限；默认 20，最大 50"},
    "max_edges":{"type":"integer","description":"返回边上限；默认 30，最大 100"}
  }
}`,
	chatToolAlertClusterAnalyze: `{
  "type":"object",
  "properties":{
    "alert_id":{"type":"string","description":"锚定告警业务 ID；缺省回退当前告警上下文；≤128 字符"},
    "window_minutes":{"type":"integer","description":"聚合窗口分钟数；默认 60，范围 1-1440"},
    "max_alerts":{"type":"integer","description":"聚合告警上限；默认 50，范围 1-200"}
  }
}`,
	chatToolSessionLifecycle: `{
  "type":"object",
  "required":["pids","evidence_id"],
  "properties":{
    "pids":{"type":"array","items":{"type":"integer"},"description":"会话 pid 数组；必须取自本次会话 postgres_activity 证据中出现的 pid"},
    "evidence_id":{"type":"string","description":"本次会话已落库的 postgres_activity 证据 ID"}
  }
}`,
	chatToolDBLogQuery: `{
  "type":"object",
  "required":["anchor_time","evidence_id"],
  "properties":{
    "anchor_time":{"type":"integer","description":"Unix 秒；必须贴近本次会话证据时间字段（±90 秒容差）"},
    "window_seconds":{"type":"integer","description":"锚点前后各扩展的窗口秒数；默认 120，最大 600（±10 分钟）"},
    "evidence_id":{"type":"string","description":"本次会话已落库的 postgres_activity 证据 ID"}
  }
}`,
	chatToolWorkloadResolve: `{
  "type":"object",
  "required":["pids","evidence_id"],
  "properties":{
    "pids":{"type":"array","items":{"type":"integer"},"description":"会话 pid 数组；必须取自本次会话 postgres_activity 证据中出现的 pid"},
    "evidence_id":{"type":"string","description":"本次会话已落库的 postgres_activity 证据 ID"}
  }
}`,
	chatToolTraceQuery: `{
  "type":"object",
  "required":["workload","anchor_time","evidence_id"],
  "properties":{
    "workload":{"type":"object","description":"工作负载标识，必须来自本次会话 workload_resolution 证据","required":["name"],"properties":{"cluster":{"type":"string","description":"集群名称或资源 ID（可省略）"},"namespace":{"type":"string","description":"命名空间（可省略，提供时参与匹配）"},"name":{"type":"string","description":"工作负载名称（必填）"}}},
    "anchor_time":{"type":"integer","description":"Unix 秒；必须贴近本次会话证据时间字段（±90 秒容差）"},
    "window_seconds":{"type":"integer","description":"锚点前后各扩展的窗口秒数；默认 120"},
    "evidence_id":{"type":"string","description":"本次会话已落库的 workload_resolution 证据 ID"}
  }
}`,
	chatToolLogsQuery: `{
  "type":"object",
  "required":["workload","anchor_time","evidence_id"],
  "properties":{
    "workload":{"type":"object","description":"工作负载标识，必须来自本次会话 workload_resolution 证据","required":["name"],"properties":{"cluster":{"type":"string","description":"集群名称或资源 ID（可省略）"},"namespace":{"type":"string","description":"命名空间（可省略，提供时参与匹配）"},"name":{"type":"string","description":"工作负载名称（必填）"}}},
    "anchor_time":{"type":"integer","description":"Unix 秒；必须贴近本次会话证据时间字段（±90 秒容差）"},
    "window_seconds":{"type":"integer","description":"锚点前后各扩展的窗口秒数；默认 120"},
    "keywords":{"type":"array","items":{"type":"string"},"description":"场景白名单内的日志关键字数组"},
    "min_severity":{"type":"string","description":"最低日志级别：TRACE/DEBUG/INFO/WARN/ERROR/FATAL；默认 WARN"},
    "evidence_id":{"type":"string","description":"本次会话已落库的 workload_resolution 证据 ID"}
  }
}`,
	chatToolChangesQuery: `{
  "type":"object",
  "required":["anchor_time","evidence_id"],
  "properties":{
    "anchor_time":{"type":"integer","description":"Unix 秒；必须贴近本次会话证据时间字段（±90 秒容差）；查询锚点前 24 小时"},
    "evidence_id":{"type":"string","description":"本次会话已落库的证据 ID"},
    "workload":{"type":"object","description":"可选工作负载标识，提供时必须来自本次会话 workload_resolution 证据","properties":{"cluster":{"type":"string","description":"集群名称或资源 ID（可省略）"},"namespace":{"type":"string","description":"命名空间（可省略）"},"name":{"type":"string","description":"工作负载名称"}}}
  }
}`,
	chatToolAppMetricsQuery: `{
  "type":"object",
  "required":["workload","metric","evidence_id"],
  "properties":{
    "workload":{"type":"object","description":"工作负载标识，必须来自本次会话 workload_resolution 证据","required":["name"],"properties":{"cluster":{"type":"string","description":"集群名称或资源 ID（可省略）"},"namespace":{"type":"string","description":"命名空间（可省略，提供时参与匹配）"},"name":{"type":"string","description":"工作负载名称（必填）"}}},
    "metric":{"type":"string","description":"应用指标白名单名称，如连接池/JVM 线程指标"},
    "window_seconds":{"type":"integer","description":"查询窗口秒数；默认 3600，最大 21600"},
    "anchor_time":{"type":"integer","description":"Unix 秒；可省略，缺省回退证据时间或告警时间"},
    "aggregator":{"type":"string","description":"聚合方式，可省略"},
    "evidence_id":{"type":"string","description":"本次会话已落库的 workload_resolution 证据 ID"}
  }
}`,
	chatToolRunbooksList: `{
  "type":"object",
  "properties":{
    "keyword":{"type":"string","description":"按模板名称/描述过滤；≤100 字符"},
    "limit":{"type":"integer","description":"返回模板条数上限；默认 10，最大 20"}
  }
}`,
	chatToolExecutionPropose: `{
  "type":"object",
  "additionalProperties":false,
  "required":["runbook_template_id","reason"],
  "properties":{
    "runbook_template_id":{"type":"string","description":"Runbook 模板 ID（必填，取自 runbooks.list 的 template_id）"},
    "parameters":{"type":"object","additionalProperties":{"type":"object"},"description":"step_id 到参数覆盖对象的映射；只能覆盖 parameter_schema 声明的参数，禁止下划线开头，总体积 ≤8KB"},
    "medium_id":{"type":"string","description":"执行介体 ID（可选，取自可用介体）"},
    "dry_run":{"type":"boolean","description":"是否仅演练；默认 false"},
    "name":{"type":"string","description":"任务名称（可选）；≤100 字符"},
    "reason":{"type":"string","description":"提议理由（必填）；≤500 字符，说明依据并引用 evidence_id"}
  }
}`,
}
