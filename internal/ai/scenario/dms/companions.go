package dms

import "strings"

// CompanionMetricSpec 描述 DMS 伴随资源证据的一个采集维度。
// 所有伴随查询只保留 kafka_instance_id 维度，避免告警规则里的其他标签
// 影响实例级对比查询；周期固定偏好 300s。
type CompanionMetricSpec struct {
	Aspect        string
	Metric        string
	Namespace     string
	DimensionKeys []string
	Period        int
}

// companionOrder 固定输出顺序，保证采集编排与审计快照确定性。
var companionOrder = []CompanionMetricSpec{
	{Aspect: "partition_count", Metric: "current_partitions", Namespace: "SYS.DMS", DimensionKeys: []string{"kafka_instance_id"}, Period: 300},
	{Aspect: "backlog", Metric: "group_msgs", Namespace: "SYS.DMS", DimensionKeys: []string{"kafka_instance_id"}, Period: 300},
	{Aspect: "topic_backlog", Metric: "topic_messages_remained", Namespace: "SYS.DMS", DimensionKeys: []string{"kafka_instance_id"}, Period: 300},
	{Aspect: "consumer_backlog", Metric: "consumer_messages_remained", Namespace: "SYS.DMS", DimensionKeys: []string{"kafka_instance_id"}, Period: 300},
	{Aspect: "message_backlog", Metric: "messages_remained", Namespace: "SYS.DMS", DimensionKeys: []string{"kafka_instance_id"}, Period: 300},
	{Aspect: "bandwidth", Metric: "network_bandwidth_usage", Namespace: "SYS.DMS", DimensionKeys: []string{"kafka_instance_id"}, Period: 300},
}

// CompanionMetrics 返回 DMS 场景的伴随指标采集计划；告警主指标按名称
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
