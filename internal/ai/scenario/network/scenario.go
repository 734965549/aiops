// Package network 实现华为云网络资源告警诊断场景：VPC / EIP / Subnet /
// Peering / Bandwidth / NAT / ER / CFW / VPCEP 与可用性探测（round_trip_time）。
// 场景知识：带宽/连接/PPS 使用率越限、连通性 RTT 升高只确认资源状态，
// 流量突增、攻击、路由/安全组变更、对端故障等驱动因必须由日志、trace、
// 拓扑与变更证据确认，平台只做保守确定性分类。
package network

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

const (
	scenarioCode   = "network"
	matchBaseScore = 65
)

const (
	gapToolMetricsQuery = "metrics.query"
	gapToolChangesQuery = "changes.query"
	gapToolLogsQuery    = "logs.query"
	gapToolTraceQuery   = "trace.query"
	gapToolTopologyGet  = "topology.get"
)

var primaryNamespaces = map[string]bool{
	"SYS.VPC":                  true,
	"SYS.NAT":                  true,
	"SYS.ER":                   true,
	"SYS.CFW":                  true,
	"SYS.VPCEP":                true,
	"SYS.VPN":                  true,
	"AGT.AVAILABILITY_MONITOR": true,
}

var primaryResourceTypes = map[string]bool{
	"vpc": true, "eip": true, "subnet": true, "peering": true, "bandwidth": true,
	"nat": true, "er": true, "cfw": true, "vpcep": true, "vpn": true, "availability_monitor": true,
}

// Scenario 实现 engine.Scenario 的云网络资源告警场景。
type Scenario struct{}

func New() *Scenario { return &Scenario{} }

func (s *Scenario) Code() string { return scenarioCode }

func (s *Scenario) Match(subject engine.DiagnosisSubject) int {
	namespace, metric := splitMetricCode(subject.MetricCode)
	if namespace == "" && subject.Labels != nil {
		namespace = strings.TrimSpace(subject.Labels["ces_namespace"])
		if metric == "" {
			metric = strings.TrimSpace(subject.Labels["metric_name"])
			if metric == "" {
				metric = strings.TrimSpace(subject.Labels["ces_metric_name"])
			}
		}
	}
	namespaceHit := primaryNamespaces[strings.ToUpper(strings.TrimSpace(namespace))]
	typeHit := primaryResourceTypes[strings.ToLower(strings.TrimSpace(subject.ResourceType))]
	if !namespaceHit && !typeHit {
		return 0
	}
	// 已知指标名可加分，但网络资源告警类型繁多，未知指标仍由本场景兜住。
	score := matchBaseScore
	if namespaceHit {
		score += 5
	}
	if typeHit {
		score += 10
	}
	if !strings.EqualFold(strings.TrimSpace(subject.ResourceType), "availability_monitor") && isLatencyMetric(metric) {
		score += 5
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

func isCapacityMetric(metric string) bool {
	m := normalizedMetric(metric)
	for _, kw := range []string{"usage", "bandwidth", "bps", "pps", "conntrack", "connection", "qps", "session"} {
		if strings.Contains(m, kw) {
			return true
		}
	}
	return false
}

func isLatencyMetric(metric string) bool {
	m := normalizedMetric(metric)
	for _, kw := range []string{"round_trip_time", "rtt", "latency", "delay"} {
		if strings.Contains(m, kw) {
			return true
		}
	}
	return false
}

func isLossMetric(metric string) bool {
	m := normalizedMetric(metric)
	for _, kw := range []string{"loss", "drop", "error", "retrans"} {
		if strings.Contains(m, kw) {
			return true
		}
	}
	return false
}

func (s *Scenario) EvidencePlan(engine.DiagnosisSubject) []engine.EvidenceRequirement {
	return []engine.EvidenceRequirement{
		{Type: "metrics", Required: true, Reason: "网络资源告警主指标是确认带宽/连接/RTT 状态的基础", GapTool: gapToolMetricsQuery},
		{Type: "metric_periodicity", Required: false, Reason: "同指标 14 天逐小时画像判断越限是业务周期还是突发", GapTool: gapToolMetricsQuery},
		{Type: "recent_changes", Required: false, Reason: "告警前 24 小时变更帮助识别路由/安全组/带宽/配置调整引入的异常", GapTool: gapToolChangesQuery},
		{Type: "application_log", Required: false, Reason: "应用日志佐证连接超时、拒绝、重传或错误突增", GapTool: gapToolLogsQuery},
		{Type: "trace", Required: false, Reason: "调用链佐证依赖调用延迟、错误或流量变化", GapTool: gapToolTraceQuery},
		{Type: "topology", Required: false, Reason: "服务依赖拓扑帮助判断受影响上下游范围", GapTool: gapToolTopologyGet},
		{Type: "cmdb_topology", Required: false, Reason: "CMDB 资源关系提供告警资源的依赖上下游与可信度溯源"},
	}
}

func (s *Scenario) PromptAppendix() string {
	return "网络资源诊断约束：带宽/连接/PPS/使用率类指标越限只确认资源指标状态，流量突增、攻击、容量不足、路由或安全组配置变化等驱动因必须由日志、trace、拓扑与变更证据确认；" +
		"round_trip_time 等 RTT 指标升高只确认探测延迟异常，对端服务、网络路径、丢包或跨地域链路等驱动因需进一步证据；" +
		"事件/状态类告警窗口内可能没有样本点，不得臆造峰值或计数曲线；" +
		"不得建议直接修改安全组、路由表、带宽或删除网络资源，任何变更只能生成待人工确认的处置计划。"
}
