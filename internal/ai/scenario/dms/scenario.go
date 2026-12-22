// Package dms 实现华为云 DMS（Kafka）告警诊断场景。
// 场景知识：分区数、消息积压与带宽使用率越限只是告警状态；
// 生产突增、消费者变慢/下线、消费组重平衡、分区分配不均或容量不足等驱动因
// 必须由伴随指标、周期画像、变更与日志证据支撑，平台只做保守确定性分类。
package dms

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

const (
	scenarioCode   = "dms"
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
	"current_partitions":         "partition_count",
	"group_msgs":                 "backlog",
	"messages_remained":          "backlog",
	"topic_messages_remained":    "backlog",
	"consumer_messages_remained": "backlog",
	"network_bandwidth_usage":    "bandwidth",
}

// Scenario 实现 engine.Scenario 的 DMS Kafka 告警场景。
type Scenario struct{}

// New 构造 DMS 场景。
func New() *Scenario { return &Scenario{} }

// Code 返回场景代码。
func (s *Scenario) Code() string { return scenarioCode }

// Match 匹配 SYS.DMS 下的分区数、消息积压与带宽使用率告警。
func (s *Scenario) Match(subject engine.DiagnosisSubject) int {
	namespace, metric := splitMetricCode(subject.MetricCode)
	if namespace == "" && subject.Labels != nil {
		namespace = strings.TrimSpace(subject.Labels["ces_namespace"])
		metric = strings.TrimSpace(subject.Labels["metric_name"])
		if metric == "" {
			metric = strings.TrimSpace(subject.Labels["ces_metric_name"])
		}
	}
	if !strings.EqualFold(namespace, "SYS.DMS") || !isPrimaryMetric(metric) {
		return 0
	}
	score := matchBaseScore
	if strings.EqualFold(strings.TrimSpace(subject.ResourceType), "dms") {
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
	_, ok := primaryMetrics[normalizedMetric(metric)]
	return ok
}

func primaryAspect(metric string) string {
	return primaryMetrics[normalizedMetric(metric)]
}

// EvidencePlan 返回 DMS 告警证据计划。metrics 是确认分区/积压/带宽状态的基础；
// 伴随指标、周期画像、变更、日志与 trace 为可选证据，未覆盖时必须在
// diagnosis.missing_evidence 如实暴露，不得伪造。
func (s *Scenario) EvidencePlan(engine.DiagnosisSubject) []engine.EvidenceRequirement {
	return []engine.EvidenceRequirement{
		{Type: "metrics", Required: true, Reason: "DMS 告警主指标是确认分区数、消息积压或带宽状态的基础", GapTool: gapToolMetricsQuery},
		{Type: "resource_saturation", Required: false, Reason: "分区数、消息积压与带宽使用率相互印证，帮助判断是否存在容量或消费瓶颈伴随", GapTool: gapToolMetricsQuery},
		{Type: "metric_periodicity", Required: false, Reason: "同指标 14 天逐小时画像回答分区/积压/带宽告警是否周期性发生", GapTool: gapToolMetricsQuery},
		{Type: "recent_changes", Required: false, Reason: "告警前 24 小时变更帮助识别发布、扩缩容或配置调整引入的 DMS 异常", GapTool: gapToolChangesQuery},
		{Type: "application_log", Required: false, Reason: "应用日志佐证消费者处理失败、重试、超时或生产者流量突增", GapTool: gapToolLogsQuery},
		{Type: "trace", Required: false, Reason: "调用链佐证生产/消费链路在告警时刻的流量与错误变化", GapTool: gapToolTraceQuery},
		{Type: "cmdb_topology", Required: false, Reason: "CMDB 织网资源关系提供告警资源的依赖上下游与可信度溯源"},
	}
}

// PromptAppendix 返回 DMS 场景知识段。
func (s *Scenario) PromptAppendix() string {
	return "DMS 诊断约束：current_partitions 越限只确认分区数量处于高位，不得臆造配额上限或分区倾斜比例；" +
		"group_msgs/messages_remained/topic_messages_remained/consumer_messages_remained 越限只确认存在消息积压，" +
		"生产速率突增、消费者处理变慢或下线、消费组重平衡与分区分配不均等驱动因必须由消费组 lag、实例与消费者指标、日志证据确认；" +
		"network_bandwidth_usage 越限只确认带宽使用率状态，不得臆造流量来源；" +
		"伴随指标只陈述测量峰值/最新值与时刻，缺失维度不得当成正常；" +
		"不得建议直接删除 topic、重置消费偏移或重启实例，任何变更只能生成待人工确认的处置计划。"
}
