package hostsat

import "strings"

// CompanionMetricSpec 描述伴随资源饱和证据的一个采集维度（3.7b 导出模式：
// 场景知识归场景包——哪些指标构成饱和对比是场景领域知识；
// 采集执行（CES 查询编排）留在 application）。
type CompanionMetricSpec struct {
	Aspect string
	Metric string
}

// companionOrder 固定输出顺序，保证采集编排与审计快照确定性。
var companionOrder = []CompanionMetricSpec{
	{Aspect: "cpu", Metric: "cpu_util"},
	{Aspect: "memory", Metric: "mem_util"},
	{Aspect: "disk", Metric: "disk_util"},
}

// CompanionMetrics 返回主机饱和场景的伴随指标采集计划：
// 告警主指标以外的其余饱和维度——cpu/mem/disk 对比是区分单资源饱和
// 与系统性饱和的核心证据（EvidencePlan resource_saturation 的采集落实）。
// 告警主指标已作为基础证据采集，重复采集浪费预算故排除。
func CompanionMetrics(alertMetric string) []CompanionMetricSpec {
	normalized := strings.ToLower(strings.TrimSpace(alertMetric))
	out := make([]CompanionMetricSpec, 0, len(companionOrder)-1)
	for _, spec := range companionOrder {
		if spec.Metric == normalized {
			continue
		}
		out = append(out, spec)
	}
	return out
}
