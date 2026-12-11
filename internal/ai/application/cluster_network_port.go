package application

import (
	"context"

	"github.com/734965549/aiops/internal/ai/evidence"
)

// ClusterNetworkPort 由 asset 上下文实现：按账号/区域返回 CCE 集群网络元数据（网络模式、容器/ENI 网段、
// 节点 ECS 实例 ID），供客户端 IP 分类使用（证据完备性 design §5.2）。数据来自云同步写入的集群资源 labels，
// 不在诊断时调用云 API。
type ClusterNetworkPort interface {
	ListClusterNetworks(ctx context.Context, q ClusterNetworkQuery) ([]evidence.CCEClusterNetwork, error)
}

// ClusterNetworkQuery 限定账号与区域；实现方不得跨账号返回集群。
type ClusterNetworkQuery struct {
	AccountID string
	Region    string
}
