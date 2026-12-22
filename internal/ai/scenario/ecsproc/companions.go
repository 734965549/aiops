package ecsproc

import "strings"

// CompanionMetricSpec 描述 ECS 进程场景的伴随资源采集维度。
type CompanionMetricSpec struct {
	Aspect        string
	Metric        string
	Namespace     string
	DimensionKeys []string
	Period        int
}

var companionOrder = []CompanionMetricSpec{
	{Aspect: "cpu", Metric: "cpu_util", Namespace: "SYS.ECS", DimensionKeys: []string{"instance_id"}, Period: 300},
	{Aspect: "memory", Metric: "mem_usedPercent", Namespace: "AGT.ECS", DimensionKeys: []string{"instance_id"}, Period: 60},
	{Aspect: "io_wait", Metric: "cpu_usage_iowait", Namespace: "AGT.ECS", DimensionKeys: []string{"instance_id"}, Period: 60},
	{Aspect: "disk_read", Metric: "disk_read_bytes_rate", Namespace: "SYS.ECS", DimensionKeys: []string{"instance_id"}, Period: 300},
	{Aspect: "disk_write", Metric: "disk_write_bytes_rate", Namespace: "SYS.ECS", DimensionKeys: []string{"instance_id"}, Period: 300},
}

// CompanionMetrics 返回 ECS 进程场景的伴随指标采集计划；告警主指标按名称剔除。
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
