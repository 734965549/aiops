package pglongtx

// CompanionMetricSpec 描述伴随资源饱和证据的一个采集维度（3.7b 导出模式，
// 与 hostsat 同形但各自独立——指标代码来自华为云 CES SYS.RDS PostgreSQL
// 实例监控项；连接数使用使用率，IO 使用 disk_io_usage（磁盘处理 I/O 请求
// 时间占比）——资源口径知识归场景包，采集执行留在 application）。
type CompanionMetricSpec struct {
	Aspect string
	Metric string
}

// CompanionMetrics 返回 PG 长事务场景的伴随资源指标采集计划。
// 它们是可选证据：单个失败只影响该维度，不阻断根因分类。
func CompanionMetrics() []CompanionMetricSpec {
	return []CompanionMetricSpec{
		{Aspect: "cpu", Metric: "rds001_cpu_util"},
		{Aspect: "memory", Metric: "rds002_mem_util"},
		{Aspect: "connections", Metric: "rds083_conn_usage"},
		{Aspect: "io", Metric: "disk_io_usage"},
	}
}
