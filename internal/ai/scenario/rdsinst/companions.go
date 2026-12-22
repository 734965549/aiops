package rdsinst

import "strings"

// CompanionMetricSpec 描述 RDS 通用场景的伴随指标采集维度。
// 查询沿用告警标签中的 RDS 实例/集群维度，周期沿用主指标推导值。
type CompanionMetricSpec struct {
	Aspect string
	Metric string
}

var companionOrder = []CompanionMetricSpec{
	{Aspect: "cpu", Metric: "rds001_cpu_util"},
	{Aspect: "memory", Metric: "rds002_mem_util"},
	{Aspect: "disk", Metric: "rds039_disk_util"},
	{Aspect: "io", Metric: "disk_io_usage"},
	{Aspect: "connection_usage", Metric: "rds083_conn_usage"},
	{Aspect: "connection_count", Metric: "rds042_database_connections"},
}

// CompanionMetrics 返回 RDS 通用场景的伴随指标采集计划；告警主指标按名称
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
