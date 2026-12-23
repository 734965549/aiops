// Package elb 实现华为云 ELB（弹性负载均衡）告警诊断场景。
// 场景知识：健康检查异常/后端异常数量/带宽、连接、QPS 使用率越限只是
// 告警状态，具体驱动因（后端 ECS 进程或端口、安全组/网络、健康检查配置、
// 节点故障、流量突增或容量不足）必须由伴随指标、后端拓扑、日志、trace 与
// 变更证据支撑，平台只做保守的确定性分类。
package elb

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

const (
	scenarioCode   = "elb"
	matchBaseScore = 80
)

// 缺口→工具映射的工具代码字面量。场景包不能 import application，
// 由 application 层测试机械校验每个声明值在只读工具注册表真实存在。
const (
	gapToolMetricsQuery = "metrics.query"
	gapToolLogsQuery    = "logs.query"
	gapToolTraceQuery   = "trace.query"
	gapToolChangesQuery = "changes.query"
	gapToolTopologyGet  = "topology.get"
)

var primaryMetrics = map[string]struct{}{
	"healthcheckunhealthy": {},
	"healthcheckrecovery":  {},
	"m9_abnormal_servers":  {},
	"ma_normal_servers":    {},
	"l4_in_bps_usage":      {},
	"l4_out_bps_usage":     {},
	"l4_con_usage":         {},
	"l4_new_con_usage":     {},
	"l4_in_pps_usage":      {},
	"l4_out_pps_usage":     {},
	"l7_qps_usage":         {},
	"l7_con_usage":         {},
}

// Scenario 实现 engine.Scenario 的 ELB 告警场景。
type Scenario struct{}

// New 构造 ELB 场景。
func New() *Scenario { return &Scenario{} }

// Code 返回场景代码。
func (s *Scenario) Code() string { return scenarioCode }

// Match 匹配 SYS.ELB 命名空间下的健康检查、后端异常数量与负载使用率告警。
func (s *Scenario) Match(subject engine.DiagnosisSubject) int {
	namespace, metric := splitMetricCode(subject.MetricCode)
	if namespace == "" && subject.Labels != nil {
		namespace = strings.TrimSpace(subject.Labels["ces_namespace"])
		metric = strings.TrimSpace(subject.Labels["metric_name"])
		if metric == "" {
			metric = strings.TrimSpace(subject.Labels["ces_metric_name"])
		}
	}
	if !strings.EqualFold(namespace, "SYS.ELB") || !isPrimaryMetric(metric) {
		return 0
	}
	score := matchBaseScore
	if strings.EqualFold(strings.TrimSpace(subject.ResourceType), "elb") {
		score += 10
	}
	return score
}

func splitMetricCode(code string) (string, string) {
	parts := strings.SplitN(strings.TrimSpace(code), "/", 2)
	if len(parts) != 2 {
		return "", ""
	}
	return parts[0], parts[1]
}

func isPrimaryMetric(metric string) bool {
	_, ok := primaryMetrics[strings.ToLower(strings.TrimSpace(metric))]
	return ok
}

func isEventHealthMetric(metric string) bool {
	switch strings.ToLower(strings.TrimSpace(metric)) {
	case "healthcheckunhealthy", "healthcheckrecovery":
		return true
	default:
		return false
	}
}

// EvidencePlan 返回 ELB 告警证据计划。metrics 是确认告警状态的基础；
// 伴随指标/周期画像/变更/日志/trace/拓扑为可选证据，未覆盖时必须在
// diagnosis.missing_evidence 如实暴露，不得伪造。
func (s *Scenario) EvidencePlan(engine.DiagnosisSubject) []engine.EvidenceRequirement {
	return []engine.EvidenceRequirement{
		{Type: "metrics", Required: true, Reason: "ELB 告警主指标或事件状态是确认告警状态的基础", GapTool: gapToolMetricsQuery},
		{Type: "resource_saturation", Required: false, Reason: "ELB 后端健康数量与带宽/连接/QPS 使用率伴随指标帮助判断是否伴随容量瓶颈或后端摘除", GapTool: gapToolMetricsQuery},
		{Type: "metric_periodicity", Required: false, Reason: "同指标 14 天逐小时画像回答问题是否周期性发生", GapTool: gapToolMetricsQuery},
		{Type: "recent_changes", Required: false, Reason: "告警前 24 小时变更帮助识别发布、扩缩容或配置调整引入的 ELB 异常", GapTool: gapToolChangesQuery},
		{Type: "application_log", Required: false, Reason: "应用日志佐证后端服务超时、5xx、连接拒绝或健康检查失败", GapTool: gapToolLogsQuery},
		{Type: "trace", Required: false, Reason: "调用链佐证后端响应变慢、错误或流量异常时刻的入口与下游行为", GapTool: gapToolTraceQuery},
		{Type: "topology", Required: false, Reason: "ELB 后端主机组与关联 ECS 拓扑帮助定位异常后端范围", GapTool: gapToolTopologyGet},
		{Type: "cmdb_topology", Required: false, Reason: "CMDB 织网资源关系提供告警资源的依赖上下游与可信度溯源"},
		{Type: "elb_backend_health", Required: false, Reason: "云侧 ELB 后端主机组成员健康状态明细（operating_status/失败原因）定位异常后端 ECS 及其存在性/用途"},
	}
}

// PromptAppendix 返回 ELB 场景知识段。
func (s *Scenario) PromptAppendix() string {
	return "ELB 诊断约束：healthCheckUnhealthy/healthCheckRecovery 是 CES 事件型健康检查指标，" +
		"窗口内可能没有可查询样本点，只能确认告警事件存在，不得臆造峰值、持续时长或后端数量；" +
		"m9_abnormal_servers 升高只确认存在异常后端服务器，ma_normal_servers <= 0 只确认无正常后端服务器；" +
		"带宽/连接/QPS 使用率越限只确认资源指标状态，业务流量突增、容量不足、攻击或后端处理变慢等驱动因必须由日志、trace、拓扑与变更证据支撑；" +
		"伴随指标只陈述测量峰值/最新值与时刻，不得臆造阈值或把缺失维度当成正常；" +
		"elb_backend_health 提供云侧后端主机组/成员的健康状态明细（operating_status、reason_code、地址/端口、实例 ID）及 CMDB 补齐的资源名称/存在状态/集群与资源组用途：必须据此明确点名异常后端资源（名称+地址/端口+实例 ID）、说明资源是否仍存在（active/stale/missing）以及后端用途；reason_code 如 CONNECT_FAILED 表示健康检查连接后端失败，不得无证据臆断为进程/配置根因，不得建议直接重启实例或修改负载均衡配置，任何变更只能生成待人工确认的处置计划。"
}
