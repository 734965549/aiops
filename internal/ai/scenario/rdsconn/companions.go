package rdsconn

// CompanionMetricSpec 描述伴随资源证据的一个采集维度。
// 连接使用率本身只给百分比；总连接数与活跃连接数是解释该百分比的
// 直接伴随指标，CPU/内存/IO 用于排除实例级资源瓶颈伴随因素。
type CompanionMetricSpec struct {
	Aspect string
	Metric string
}

// CompanionMetrics 返回连接使用率场景的伴随指标采集计划。
// 它们是可选证据：单个失败只影响该维度，不阻断连接使用率状态分类。
func CompanionMetrics() []CompanionMetricSpec {
	return []CompanionMetricSpec{
		{Aspect: "cpu", Metric: "rds001_cpu_util"},
		{Aspect: "memory", Metric: "rds002_mem_util"},
		{Aspect: "io", Metric: "disk_io_usage"},
		{Aspect: "connection_count", Metric: connectionCountMetric},
		{Aspect: "active_connections", Metric: activeConnectionsMetric},
	}
}
