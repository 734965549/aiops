package huawei

import (
	"context"
	"strings"

	ccemodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/cce/v3/model"

	"github.com/734965549/aiops/internal/observability/domain"
)

// 批次 3.6c（降级方案）：CCE cluster→node 关系采集。
//
// 降级登记：CCE 管理 API（ListClusters/ListNodes）不暴露 Ingress/Service/Pod 等 K8s 对象，
// 本子计划确认的降级为 cluster→node(ECS) 关系。Pod 级观测不走 kubeconfig 直连，而是经
// CCE Kubernetes API 网关以 IAM 身份只读访问（cce_kube_client.go，授权为集群级只读 RBAC，
// 证据完备性 P1-2；订正此前“需要 kubeconfig”的能力评估）。
// Node.Status.ServerId 为节点对应的 ECS 实例 ID（已验证字段）；空值跳过不猜边。
// ListNodes 失败/超预算标记 node_fetch_incomplete=true，不静默省略。

const (
	maxCCENodeIDsPerCluster = 100
	cceNodeAPICallBudget    = 50
)

// cceNodeLister ListNodes 的最小接口（便于测试伪造）。
type cceNodeLister interface {
	ListNodes(request *ccemodel.ListNodesRequest) (*ccemodel.ListNodesResponse, error)
}

// attachCCENodeLabels 为 CCE 集群采集节点的已验证 ECS 实例 ID 清单。
func attachCCENodeLabels(ctx context.Context, client cceNodeLister, cluster ccemodel.Cluster, resource *domain.CloudResource, budget *int) {
	clusterID := clusterUID(cluster)
	if clusterID == "" {
		return
	}
	if *budget <= 0 {
		markCCENodeIncomplete(resource)
		return
	}
	*budget--
	resp, err := client.ListNodes(&ccemodel.ListNodesRequest{ClusterId: clusterID})
	if err != nil {
		logResourceError(ctx, "cce_node", "", err)
		markCCENodeIncomplete(resource)
		return
	}
	if resp == nil || resp.Items == nil {
		return
	}
	ids := make([]string, 0, maxCCENodeIDsPerCluster)
	incomplete := false
	for _, node := range *resp.Items {
		if len(ids) >= maxCCENodeIDsPerCluster {
			incomplete = true
			break
		}
		if node.Status == nil || node.Status.ServerId == nil {
			continue
		}
		if id := strings.TrimSpace(*node.Status.ServerId); id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		if resource.Labels == nil {
			resource.Labels = map[string]string{}
		}
		resource.Labels["node_instance_ids"] = strings.Join(dedupeStrings(ids), ",")
		if incomplete {
			resource.Labels["node_fetch_incomplete"] = "true"
		}
	}
}

func clusterUID(cluster ccemodel.Cluster) string {
	if cluster.Metadata == nil || cluster.Metadata.Uid == nil {
		return ""
	}
	return strings.TrimSpace(*cluster.Metadata.Uid)
}

func markCCENodeIncomplete(resource *domain.CloudResource) {
	if resource.Labels == nil {
		resource.Labels = map[string]string{}
	}
	resource.Labels["node_fetch_incomplete"] = "true"
}
