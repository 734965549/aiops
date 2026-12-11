package huawei

import (
	"strings"

	ccemodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/cce/v3/model"
)

// 证据完备性 P1-1：CCE 集群网络元数据。
//
// 来自 ListClusters 响应里已经携带的 spec（无额外 API 调用），写入集群资源 labels，
// 供 AI 诊断把数据库会话的客户端 IP 分类为 Pod IP / 节点 IP / ECS IP（design §5.2）。
// 只记录网络模式与网段这类基础设施属性，不含凭据。
const maxCCENetworkLabelEntries = 20

// attachCCENetworkLabels 把集群网络模式与容器/ENI 网段写入 labels；字段缺失时不写空标签。
//
//	cce_category            CCE 或 Turbo（集群类别）
//	container_network_mode  overlay_l2 / vpc-router / eni（容器网络模型）
//	container_cidrs         容器网段列表（逗号分隔；cidrs 优先，退化到已废弃的 cidr）
//	eni_subnet_ids          Turbo 容器网卡所在子网 ID 列表
//	eni_subnet_cidrs        已废弃的 eniSubnetCIDR（官方标注“废弃中”，仅存在时记录）
func attachCCENetworkLabels(spec *ccemodel.ClusterSpec, labels map[string]string) {
	if spec == nil || labels == nil {
		return
	}
	if spec.Category != nil {
		if v := strings.TrimSpace(spec.Category.Value()); v != "" {
			labels["cce_category"] = v
		}
	}
	if spec.ContainerNetwork != nil {
		if v := strings.TrimSpace(spec.ContainerNetwork.Mode.Value()); v != "" {
			labels["container_network_mode"] = v
		}
		cidrs := []string{}
		if spec.ContainerNetwork.Cidrs != nil {
			for _, item := range *spec.ContainerNetwork.Cidrs {
				cidrs = append(cidrs, item.Cidr)
			}
		}
		if len(cidrs) == 0 && spec.ContainerNetwork.Cidr != nil {
			cidrs = append(cidrs, *spec.ContainerNetwork.Cidr)
		}
		if joined := joinLabelList(cidrs); joined != "" {
			labels["container_cidrs"] = joined
		}
	}
	if spec.EniNetwork != nil {
		subnetIDs := make([]string, 0, len(spec.EniNetwork.Subnets))
		for _, subnet := range spec.EniNetwork.Subnets {
			subnetIDs = append(subnetIDs, subnet.SubnetID)
		}
		if spec.EniNetwork.EniSubnetId != nil {
			subnetIDs = append(subnetIDs, *spec.EniNetwork.EniSubnetId)
		}
		if joined := joinLabelList(subnetIDs); joined != "" {
			labels["eni_subnet_ids"] = joined
		}
		if spec.EniNetwork.EniSubnetCIDR != nil {
			if joined := joinLabelList([]string{*spec.EniNetwork.EniSubnetCIDR}); joined != "" {
				labels["eni_subnet_cidrs"] = joined
			}
		}
	}
}

// joinLabelList 去空去重并限量后用逗号连接，保持输入顺序。
func joinLabelList(values []string) string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
		if len(out) >= maxCCENetworkLabelEntries {
			break
		}
	}
	return strings.Join(out, ",")
}
