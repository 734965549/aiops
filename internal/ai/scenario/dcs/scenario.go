// Package dcs 实现华为云 DCS（Redis）告警诊断场景。
// 场景知识：内存使用率与 CPU 使用率越限只是告警状态；
// key 数量/大 key、未设置 TTL、内存碎片、淘汰策略、热点访问、慢命令、
// 连接并发增长或实例规格不足等驱动因必须由伴随指标、周期画像、变更与
// 日志证据支撑，平台只做保守确定性分类。
package dcs

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

const (
	scenarioCode   = "dcs"
	matchBaseScore = 80
)

// 缺口→工具映射的工具代码字面量。场景包不能 import application，
// 由 application 层测试机械校验每个声明值在只读工具注册表真实存在。
const (
	gapToolMetricsQuery = "metrics.query"
	gapToolChangesQuery = "changes.query"
	gapToolLogsQuery    = "logs.query"
	gapToolTraceQuery   = "trace.query"
)

var primaryMetrics = map[string]string{
	"memory_usage": "memory",
	"cpu_usage":    "cpu",
}

type eventSpec struct {
	Code  string
	Label string
}

// eventMetrics 登记 SYS.DCS 事件型指标（大小写不敏感）：主备切换/节点状态异常与恢复。
var eventMetrics = map[string]eventSpec{
	"masterstandbyfailover":   {"dcs_master_standby_failover_event", "DCS 主备切换事件"},
	"redisnodestatusabnormal": {"dcs_node_status_abnormal_event", "DCS 节点状态异常事件"},
	"redisnodestatusnormal":   {"dcs_node_status_normal_event", "DCS 节点状态恢复事件"},
}

// Scenario 实现 engine.Scenario 的 DCS Redis 告警场景。
type Scenario struct{}

// New 构造 DCS 场景。
func New() *Scenario { return &Scenario{} }

// Code 返回场景代码。
func (s *Scenario) Code() string { return scenarioCode }

// Match 匹配 SYS.DCS 下的内存使用率与 CPU 使用率告警。
func (s *Scenario) Match(subject engine.DiagnosisSubject) int {
	namespace, metric := splitMetricCode(subject.MetricCode)
	if namespace == "" && subject.Labels != nil {
		namespace = strings.TrimSpace(subject.Labels["ces_namespace"])
		metric = strings.TrimSpace(subject.Labels["metric_name"])
		if metric == "" {
			metric = strings.TrimSpace(subject.Labels["ces_metric_name"])
		}
	}
	if !strings.EqualFold(namespace, "SYS.DCS") || !isPrimaryMetric(metric) {
		return 0
	}
	score := matchBaseScore
	if strings.EqualFold(strings.TrimSpace(subject.ResourceType), "dcs") {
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

func normalizedMetric(metric string) string {
	return strings.ToLower(strings.TrimSpace(metric))
}

func isPrimaryMetric(metric string) bool {
	key := normalizedMetric(metric)
	if _, ok := primaryMetrics[key]; ok {
		return true
	}
	_, ok := eventMetrics[key]
	return ok
}

func eventSpecOf(metric string) (eventSpec, bool) {
	spec, ok := eventMetrics[normalizedMetric(metric)]
	return spec, ok
}

func primaryAspect(metric string) string {
	return primaryMetrics[normalizedMetric(metric)]
}

// EvidencePlan 返回 DCS 告警证据计划。metrics 是确认内存/CPU 状态的基础；
// 伴随指标、周期画像、变更、日志与 trace 为可选证据，未覆盖时必须在
// diagnosis.missing_evidence 如实暴露，不得伪造。
func (s *Scenario) EvidencePlan(engine.DiagnosisSubject) []engine.EvidenceRequirement {
	return []engine.EvidenceRequirement{
		{Type: "metrics", Required: true, Reason: "DCS 告警主指标是确认内存或 CPU 使用率越限的基础", GapTool: gapToolMetricsQuery},
		{Type: "resource_saturation", Required: false, Reason: "内存与 CPU 使用率相互印证，帮助区分内存压力是否伴随实例计算瓶颈", GapTool: gapToolMetricsQuery},
		{Type: "metric_periodicity", Required: false, Reason: "同指标 14 天逐小时画像回答内存/CPU 告警是否周期性发生", GapTool: gapToolMetricsQuery},
		{Type: "recent_changes", Required: false, Reason: "告警前 24 小时变更帮助识别发布、缓存策略或实例规格调整引入的异常", GapTool: gapToolChangesQuery},
		{Type: "application_log", Required: false, Reason: "应用日志佐证缓存超时、连接失败、降级或重试风暴", GapTool: gapToolLogsQuery},
		{Type: "trace", Required: false, Reason: "调用链佐证告警时刻缓存访问延迟、错误或流量变化", GapTool: gapToolTraceQuery},
		{Type: "cmdb_topology", Required: false, Reason: "CMDB 织网资源关系提供告警资源的依赖上下游与可信度溯源"},
	}
}

// PromptAppendix 返回 DCS 场景知识段。
func (s *Scenario) PromptAppendix() string {
	return "DCS 诊断约束：masterStandbyFailover/redisNodeStatusAbnormal/redisNodeStatusNormal 是 CES 事件型指标，窗口内可能没有可查询样本点，只能确认事件存在，不得臆造切换耗时、节点数量或影响范围；" +
		"memory_usage 越限只确认内存使用率处于高位，" +
		"不得臆造 key 数量、大 key、内存碎片、TTL 或淘汰策略配置；" +
		"cpu_usage 越限只确认 CPU 使用率处于高位，热点 key、慢命令、连接并发增长或规格不足等驱动因必须由命令统计、慢日志、连接与业务证据确认；" +
		"伴随指标只陈述测量峰值/最新值与时刻，缺失维度不得当成正常；" +
		"不得建议直接清空数据、执行 FLUSHALL/FLUSHDB 或重启实例，任何配置变更只能生成待人工确认的处置计划。"
}
