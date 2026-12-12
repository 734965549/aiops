package signoz

import (
	"context"
	"strings"
)

// 服务-工作负载绑定观测（证据完备性 P1-3，adr-cmdb-trust-provenance 决策 7）。
//
// 经 OTel Collector 的 k8sattributes 处理器由平台侧（非应用自报）给遥测打上 k8s.* 资源属性；
// 这里按 service.name 与这些属性分组计数，得到“哪个 service.name 运行在哪个工作负载上”的机器观测。
// 未经真实 SigNoz 实例校准：分组键形态按 SigNoz v3 builder 的 resource 属性约定实现，
// 响应 labels 键名做宽容解析，现场验收如有偏差按错误信息再校准。

// 工作负载类属性键（OTel semantic conventions，k8sattributes 默认可提取）。
var workloadAttributeKeys = []struct {
	Key  string
	Kind string
}{
	{"k8s.deployment.name", "Deployment"},
	{"k8s.statefulset.name", "StatefulSet"},
	{"k8s.daemonset.name", "DaemonSet"},
	{"k8s.job.name", "Job"},
	{"k8s.cronjob.name", "CronJob"},
}

// ServiceWorkloadObservation 是窗口内观测到的一组 service.name 与 k8s 工作负载属性。
// WorkloadName 为空表示该 service.name 的遥测没有任何 k8s 工作负载属性（k8sattributes 缺失或非容器进程）。
type ServiceWorkloadObservation struct {
	ServiceName  string
	ClusterName  string
	Namespace    string
	WorkloadKind string
	WorkloadName string
	Count        int
}

// ListServiceWorkloadObservations 用 count 聚合按 service.name + k8s 资源属性分组。
// dataSource 取 logs 或 traces（二者资源属性口径一致）。
func (c *Client) ListServiceWorkloadObservations(ctx context.Context, ep Endpoint, dataSource string, from, to int64) ([]ServiceWorkloadObservation, error) {
	serviceKey := filterKey{Key: "service.name", DataType: "string", Type: "resource"}
	if strings.EqualFold(strings.TrimSpace(dataSource), "traces") {
		serviceKey = filterKey{Key: "serviceName", DataType: "string", Type: "tag"}
	}
	groupBy := []filterKey{serviceKey,
		{Key: "k8s.cluster.name", DataType: "string", Type: "resource"},
		{Key: "k8s.namespace.name", DataType: "string", Type: "resource"},
	}
	for _, attr := range workloadAttributeKeys {
		groupBy = append(groupBy, filterKey{Key: attr.Key, DataType: "string", Type: "resource"})
	}
	windowSeconds := int((to - from) / 1000)
	if windowSeconds < 60 {
		windowSeconds = 60
	}
	spec := builderQuerySpec{
		QueryName: "A", DataSource: dataSource, AggregateOperator: "count", Expression: "A",
		GroupBy: groupBy, StepInterval: windowSeconds, Limit: 1000,
	}
	req := queryRangeRequest{Start: from, End: to, Step: int64(windowSeconds)}
	req.Req.QueryType = "builder"
	req.Req.PanelType = "graph"
	req.Req.BuilderSpec = map[string]builderQuerySpec{"A": spec}
	resp, err := c.doQueryRange(ctx, ep, req)
	if err != nil {
		return nil, err
	}
	out := []ServiceWorkloadObservation{}
	for _, result := range resp.Data.Results {
		for _, series := range result.Series {
			observation := mapWorkloadSeries(series.Labels, series.LabelsArray)
			if observation.ServiceName == "" {
				continue
			}
			for _, point := range series.Points {
				observation.Count += int(numberFieldValue(point.Value))
			}
			out = append(out, observation)
		}
	}
	return out, nil
}

// mapWorkloadSeries 从分组 labels 取 service.name 与 k8s 属性；同一 series 里多个工作负载类属性同时非空
// （异常数据）时不猜，按固定优先级取第一个，由调用方以计数与唯一约束消化。
func mapWorkloadSeries(labels map[string]string, labelsArray []map[string]string) ServiceWorkloadObservation {
	lookup := func(keys ...string) string {
		for _, key := range keys {
			if v := strings.TrimSpace(labels[key]); v != "" {
				return v
			}
		}
		for _, entry := range labelsArray {
			for _, key := range keys {
				if v := strings.TrimSpace(entry[key]); v != "" {
					return v
				}
			}
		}
		return ""
	}
	observation := ServiceWorkloadObservation{
		ServiceName: seriesServiceName(labels, labelsArray),
		ClusterName: lookup("k8s.cluster.name", "k8s_cluster_name"),
		Namespace:   lookup("k8s.namespace.name", "k8s_namespace_name"),
	}
	for _, attr := range workloadAttributeKeys {
		if name := lookup(attr.Key, strings.ReplaceAll(attr.Key, ".", "_")); name != "" {
			observation.WorkloadKind, observation.WorkloadName = attr.Kind, name
			break
		}
	}
	return observation
}
