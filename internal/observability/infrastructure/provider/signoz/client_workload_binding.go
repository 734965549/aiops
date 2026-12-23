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
//
// 真实 SigNoz（203 实例）校准结论（2026-12-23）：
//   - 一次 groupBy 带上全部 5 个工作负载属性时，若其中某属性键在当前数据里不存在，
//     SigNoz 会返回 200 但 series 为空；因此按工作负载类型逐项查询（每次只带一个 kind 键）。
//   - EE 构建的聚合数据点在 series.values 而非 points，必须用 dataPoints() 读取计数。
//   - 若所有工作负载类型均无观测，再退回仅按 service.name 的基线查询：用于区分
//     “确实没有遥测”（observed=0）与“有遥测但缺少 k8sattributes”（observed>0, bindable=0）。
func (c *Client) ListServiceWorkloadObservations(ctx context.Context, ep Endpoint, dataSource string, from, to int64) ([]ServiceWorkloadObservation, error) {
	serviceKey := filterKey{Key: "service.name", DataType: "string", Type: "resource"}
	if strings.EqualFold(strings.TrimSpace(dataSource), "traces") {
		serviceKey = filterKey{Key: "serviceName", DataType: "string", Type: "tag"}
	}
	clusterKey := filterKey{Key: "k8s.cluster.name", DataType: "string", Type: "resource"}
	namespaceKey := filterKey{Key: "k8s.namespace.name", DataType: "string", Type: "resource"}
	out := []ServiceWorkloadObservation{}
	for _, attr := range workloadAttributeKeys {
		groupBy := []filterKey{serviceKey, clusterKey, namespaceKey, {Key: attr.Key, DataType: "string", Type: "resource"}}
		observations, err := c.listServiceWorkloadSeries(ctx, ep, dataSource, from, to, groupBy)
		if err != nil {
			return nil, err
		}
		for _, observation := range observations {
			if observation.WorkloadKind == "" || observation.WorkloadName == "" {
				continue
			}
			out = append(out, observation)
		}
	}
	if len(out) > 0 {
		return out, nil
	}
	// 没有任何可绑定工作负载观测：用 service.name 基线判断是否存在遥测（k8sattributes 缺失口径）。
	return c.listServiceWorkloadSeries(ctx, ep, dataSource, from, to, []filterKey{serviceKey})
}

func (c *Client) listServiceWorkloadSeries(ctx context.Context, ep Endpoint, dataSource string, from, to int64, groupBy []filterKey) ([]ServiceWorkloadObservation, error) {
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
			for _, point := range series.dataPoints() {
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
