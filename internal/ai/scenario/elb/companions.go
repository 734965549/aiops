package elb

import "strings"

// CompanionMetricSpec 描述 ELB 伴随资源证据的一个采集维度。
// 所有伴随查询只保留 lbaas_instance_id 维度，避免告警规则里可能携带的
// lbaas_pool_id/lbaas_listener_id 影响实例级对比查询。
type CompanionMetricSpec struct {
	Aspect        string
	Metric        string
	Namespace     string
	DimensionKeys []string
	Period        int
}

// companionOrder 固定输出顺序，保证采集编排与审计快照确定性。
// 指标按华为 CES SYS.ELB 官方口径选择；l7_* 在 L4 实例上可能返回空序列，
// 作为覆盖缺口如实呈现，不伪造数据。
var companionOrder = []CompanionMetricSpec{
	{Aspect: "backend_unhealthy", Metric: "m9_abnormal_servers", Namespace: "SYS.ELB", DimensionKeys: []string{"lbaas_instance_id"}, Period: 300},
	{Aspect: "backend_healthy", Metric: "ma_normal_servers", Namespace: "SYS.ELB", DimensionKeys: []string{"lbaas_instance_id"}, Period: 300},
	{Aspect: "ingress_bandwidth", Metric: "l4_in_bps_usage", Namespace: "SYS.ELB", DimensionKeys: []string{"lbaas_instance_id"}, Period: 300},
	{Aspect: "egress_bandwidth", Metric: "l4_out_bps_usage", Namespace: "SYS.ELB", DimensionKeys: []string{"lbaas_instance_id"}, Period: 300},
	{Aspect: "concurrent_connections", Metric: "l4_con_usage", Namespace: "SYS.ELB", DimensionKeys: []string{"lbaas_instance_id"}, Period: 300},
	{Aspect: "l7_qps", Metric: "l7_qps_usage", Namespace: "SYS.ELB", DimensionKeys: []string{"lbaas_instance_id"}, Period: 300},
	{Aspect: "l7_concurrent_connections", Metric: "l7_con_usage", Namespace: "SYS.ELB", DimensionKeys: []string{"lbaas_instance_id"}, Period: 300},
}

// CompanionMetrics 返回 ELB 场景的伴随指标采集计划；告警主指标按指标名
// 精确排除避免重复采集（健康检查事件指标不在伴随清单中，保持全部采集）。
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
