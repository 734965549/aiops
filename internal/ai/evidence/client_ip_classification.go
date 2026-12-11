package evidence

import (
	"net/netip"
	"strings"
)

// 客户端 IP 分类（证据完备性 design §5.2，P1-1）。
//
// 数据库会话里的 client_ip 先判断“它是什么”，再决定怎么归属：落在集群容器/ENI 网段是 Pod IP，
// 属于某个 CCE 节点 ECS 的私网 IP 是节点 IP，其余云同步 ECS 私网 IP 是 ECS IP，都不命中为 unknown。
// 完整 IP 只在采集内存阶段作为入参，分类结果不含 IP。

const (
	ClientIPClassPod     = "pod_ip"
	ClientIPClassNode    = "node_ip"
	ClientIPClassECS     = "ecs_ip"
	ClientIPClassUnknown = "unknown"

	ClientIPBasisContainerCIDR   = "container_cidr"
	ClientIPBasisENISubnetCIDR   = "eni_subnet_cidr"
	ClientIPBasisCCENodeResource = "cce_node_resource"
	ClientIPBasisECSResource     = "ecs_resource"
	ClientIPBasisNone            = "none"

	// 分类附带的 limitation 稳定标识（同时也是缺口码）。
	LimitationOverlaySNATNodeOnly = GapOverlaySNATNodeOnly
	LimitationNoResourceForIP     = "no_resource_for_client_ip"
)

// 容器网络模型取值（CCE ContainerNetwork.Mode）。
const (
	CCENetworkModeOverlay   = "overlay_l2"
	CCENetworkModeVPCRouter = "vpc-router"
	CCENetworkModeENI       = "eni"
)

// CCEClusterNetwork 是一个 CCE 集群的网络元数据（来自 CMDB 集群资源 labels，由云同步写入）。
// NodeInstanceIDs 是节点对应的 ECS 云实例 ID（labels.node_instance_ids）。
type CCEClusterNetwork struct {
	ResourceID          string   `json:"resource_id"`
	Name                string   `json:"name,omitempty"`
	Category            string   `json:"category,omitempty"`
	Mode                string   `json:"mode,omitempty"`
	ContainerCIDRs      []string `json:"container_cidrs,omitempty"`
	ENISubnetCIDRs      []string `json:"eni_subnet_cidrs,omitempty"`
	NodeInstanceIDs     []string `json:"node_instance_ids,omitempty"`
	NodeFetchIncomplete bool     `json:"node_fetch_incomplete,omitempty"`
}

// HasNetworkMetadata 表示该集群同步到了可用于分类的网段信息；
// 云同步在本切片之前写入的集群资源没有这些 labels，需要重新同步后才可用。
func (c CCEClusterNetwork) HasNetworkMetadata() bool {
	return len(c.ContainerCIDRs) > 0 || len(c.ENISubnetCIDRs) > 0
}

// ClusterNetworkFromLabels 从集群资源 labels 解析网络元数据（labels 由 huawei provider 的
// attachCCENetworkLabels/attachCCENodeLabels 写入）。
func ClusterNetworkFromLabels(resourceID, name string, labels map[string]string) CCEClusterNetwork {
	return CCEClusterNetwork{
		ResourceID:          resourceID,
		Name:                name,
		Category:            strings.TrimSpace(labels["cce_category"]),
		Mode:                strings.TrimSpace(labels["container_network_mode"]),
		ContainerCIDRs:      splitLabelList(labels["container_cidrs"]),
		ENISubnetCIDRs:      splitLabelList(labels["eni_subnet_cidrs"]),
		NodeInstanceIDs:     splitLabelList(labels["node_instance_ids"]),
		NodeFetchIncomplete: strings.EqualFold(strings.TrimSpace(labels["node_fetch_incomplete"]), "true"),
	}
}

func splitLabelList(raw string) []string {
	out := []string{}
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// ClientIPOwner 是 CMDB 按私网 IP 精确匹配到的云同步资源（可为空：IP 不属于任何已同步资源）。
type ClientIPOwner struct {
	ResourceID        string
	CloudResourceID   string
	CloudResourceType string
}

// ClientIPClassification 是单个客户端 IP 的分类结果（不含 IP）。
type ClientIPClassification struct {
	Class string
	Basis string
	// Cluster* 在 pod_ip/node_ip 时给出归属集群；多个集群的网段都命中时 Ambiguous=true 且不选择集群。
	ClusterResourceID string
	ClusterName       string
	ClusterMode       string
	Ambiguous         bool
	// OwnerResourceID 是 node_ip/ecs_ip 时命中的 CMDB 资源业务 ID。
	OwnerResourceID string
	Limitations     []string
}

// ClassifyClientIP 按“容器/ENI 网段 → 节点 ECS → 其它 ECS → unknown”的顺序分类。
// owner 是调用方用同账号/区域私网 IP 精确匹配得到的唯一 CMDB 资源；匹配到多个时调用方应传 nil，
// 不得猜测归属。容器隧道网络（overlay_l2）访问集群外地址通常经节点源地址转换，节点 IP 只能说明来自该节点，
// 因此该情形附带 overlay_snat_node_only；是否真实发生转换需按集群实测（前置 E7），这里只做模式层面的提示。
func ClassifyClientIP(ip string, clusters []CCEClusterNetwork, owner *ClientIPOwner) ClientIPClassification {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return ClientIPClassification{Class: ClientIPClassUnknown, Basis: ClientIPBasisNone, Limitations: []string{LimitationNoResourceForIP}}
	}
	addr = addr.Unmap()
	if match := matchClusterCIDRs(addr, clusters); match.found {
		return podClassification(match)
	}
	if owner != nil && (strings.TrimSpace(owner.CloudResourceID) != "" || strings.TrimSpace(owner.ResourceID) != "") {
		if cluster, ok := clusterOfNode(owner.CloudResourceID, clusters); ok {
			out := ClientIPClassification{
				Class: ClientIPClassNode, Basis: ClientIPBasisCCENodeResource, OwnerResourceID: owner.ResourceID,
				ClusterResourceID: cluster.ResourceID, ClusterName: cluster.Name, ClusterMode: cluster.Mode,
			}
			if cluster.Mode == CCENetworkModeOverlay {
				out.Limitations = append(out.Limitations, LimitationOverlaySNATNodeOnly)
			}
			return out
		}
		return ClientIPClassification{Class: ClientIPClassECS, Basis: ClientIPBasisECSResource, OwnerResourceID: owner.ResourceID}
	}
	return ClientIPClassification{Class: ClientIPClassUnknown, Basis: ClientIPBasisNone, Limitations: []string{LimitationNoResourceForIP}}
}

type cidrMatch struct {
	found    bool
	basis    string
	clusters []CCEClusterNetwork
}

func matchClusterCIDRs(addr netip.Addr, clusters []CCEClusterNetwork) cidrMatch {
	out := cidrMatch{}
	for _, cluster := range clusters {
		basis := ""
		if cidrsContain(cluster.ContainerCIDRs, addr) {
			basis = ClientIPBasisContainerCIDR
		} else if cidrsContain(cluster.ENISubnetCIDRs, addr) {
			basis = ClientIPBasisENISubnetCIDR
		}
		if basis == "" {
			continue
		}
		out.found = true
		if out.basis == "" {
			out.basis = basis
		}
		out.clusters = append(out.clusters, cluster)
	}
	return out
}

func cidrsContain(cidrs []string, addr netip.Addr) bool {
	for _, raw := range cidrs {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err == nil && prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func podClassification(match cidrMatch) ClientIPClassification {
	out := ClientIPClassification{Class: ClientIPClassPod, Basis: match.basis}
	if len(match.clusters) > 1 {
		out.Ambiguous = true
		return out
	}
	cluster := match.clusters[0]
	out.ClusterResourceID, out.ClusterName, out.ClusterMode = cluster.ResourceID, cluster.Name, cluster.Mode
	return out
}

func clusterOfNode(cloudResourceID string, clusters []CCEClusterNetwork) (CCEClusterNetwork, bool) {
	cloudResourceID = strings.TrimSpace(cloudResourceID)
	if cloudResourceID == "" {
		return CCEClusterNetwork{}, false
	}
	for _, cluster := range clusters {
		for _, nodeID := range cluster.NodeInstanceIDs {
			if nodeID == cloudResourceID {
				return cluster, true
			}
		}
	}
	return CCEClusterNetwork{}, false
}
