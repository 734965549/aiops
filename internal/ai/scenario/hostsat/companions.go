package hostsat

import "strings"

// CompanionMetricSpec 描述伴随资源证据的一个采集维度（3.7b 导出模式：
// 场景知识归场景包——哪些指标构成主机负载对比是场景领域知识；
// 采集执行（CES 查询编排）留在 application）。
type CompanionMetricSpec struct {
	Aspect string
	Metric string
	// Namespace 为空时沿用告警主指标命名空间；ECS 伴随指标必须显式区分 SYS/AGT。
	Namespace string
	// DimensionKeys 非空时只保留这些维度键，避免沿用告警规则里的 disk 挂载点等过滤。
	DimensionKeys []string
	// Period 为该指标 CES 聚合粒度；0 表示沿用告警推导值。
	Period int
}

// companionOrder 固定输出顺序，保证采集编排与审计快照确定性。
// 指标按华为 CES 官方口径选择：
// - cpu_util 是 SYS.ECS 基础 CPU 使用率，所有镜像/虚拟化形态可用；
// - mem_usedPercent/cpu_usage_iowait 是 AGT.ECS agent 指标，未安装 agent 时诚实记为缺失；
// - network_vm_* 是 KVM/QingTian 的带外网络总量；Xen/SR-IOV 缺数时不臆造带内替代值。
var companionOrder = []CompanionMetricSpec{
	{Aspect: "cpu", Metric: "cpu_util", Namespace: "SYS.ECS", DimensionKeys: []string{"instance_id"}, Period: 300},
	{Aspect: "memory", Metric: "mem_usedPercent", Namespace: "AGT.ECS", DimensionKeys: []string{"instance_id"}, Period: 60},
	{Aspect: "io_wait", Metric: "cpu_usage_iowait", Namespace: "AGT.ECS", DimensionKeys: []string{"instance_id"}, Period: 60},
	{Aspect: "disk_read", Metric: "disk_read_bytes_rate", Namespace: "SYS.ECS", DimensionKeys: []string{"instance_id"}, Period: 300},
	{Aspect: "disk_write", Metric: "disk_write_bytes_rate", Namespace: "SYS.ECS", DimensionKeys: []string{"instance_id"}, Period: 300},
	{Aspect: "network_in", Metric: "network_vm_bandwidth_in", Namespace: "SYS.ECS", DimensionKeys: []string{"instance_id"}, Period: 300},
	{Aspect: "network_out", Metric: "network_vm_bandwidth_out", Namespace: "SYS.ECS", DimensionKeys: []string{"instance_id"}, Period: 300},
	{Aspect: "connections", Metric: "network_vm_connections", Namespace: "SYS.ECS", DimensionKeys: []string{"instance_id"}, Period: 300},
}

// CompanionMetrics 返回主机饱和场景的伴随指标采集计划。
// 告警主指标已作为基础证据采集，按精确指标名排除避免重复；跨层指标
// （例如告警是 AGT.ECS cpu_usage、伴随是 SYS.ECS cpu_util）不视为重复，
// 可用于交叉验证虚拟化层与 OS 内视角差异。
func CompanionMetrics(alertMetric string) []CompanionMetricSpec {
	normalized := strings.ToLower(strings.TrimSpace(alertMetric))
	out := make([]CompanionMetricSpec, 0, len(companionOrder)-1)
	for _, spec := range companionOrder {
		if strings.ToLower(spec.Metric) == normalized {
			continue
		}
		out = append(out, spec)
	}
	return out
}
