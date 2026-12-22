package dcs

import "strings"

// CompanionMetricSpec 描述 DCS 伴随资源证据的一个采集维度。
// DCS 集群实例可能带节点维度，伴随查询沿用告警标签中的实例/节点维度，
// 不额外收窄也不扩展无关标签；周期固定偏好 300s。
type CompanionMetricSpec struct {
	Aspect    string
	Metric    string
	Namespace string
	Period    int
}

// companionOrder 固定输出顺序，保证采集编排与审计快照确定性。
var companionOrder = []CompanionMetricSpec{
	{Aspect: "memory", Metric: "memory_usage", Namespace: "SYS.DCS", Period: 300},
	{Aspect: "cpu", Metric: "cpu_usage", Namespace: "SYS.DCS", Period: 300},
}

// CompanionMetrics 返回 DCS 场景的伴随指标采集计划；告警主指标按名称
// 精确排除避免重复采集。
func CompanionMetrics(alertMetric string) []CompanionMetricSpec {
	normalized := strings.ToLower(strings.TrimSpace(alertMetric))
	out := make([]CompanionMetricSpec, 0, len(companionOrder))
	for _, spec := range companionOrder {
		if strings.ToLower(spec.Metric) == normalized {
			continue
		}
		out = append(out, spec)
	}
	return out
}
