package asset

import (
	"context"
	"strings"

	aiapplication "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
)

// clusterNetworkListerLimit 是单账号单区域最多读取的 CCE 集群资源数。
const clusterNetworkListerLimit = 200

// cloudResourceLister 是适配器依赖的最小 asset 仓储面。
type cloudResourceLister interface {
	ListCloudResourcesPaged(ctx context.Context, filter assetdomain.CloudResourceFilter) ([]assetdomain.Resource, error)
}

// ClusterNetworkAdapter 把 CMDB 里云同步的 CCE 集群资源适配为 AI 的 ClusterNetworkPort。
type ClusterNetworkAdapter struct {
	resources cloudResourceLister
}

func NewClusterNetworkAdapter(resources cloudResourceLister) *ClusterNetworkAdapter {
	return &ClusterNetworkAdapter{resources: resources}
}

var _ aiapplication.ClusterNetworkPort = (*ClusterNetworkAdapter)(nil)

func (a *ClusterNetworkAdapter) ListClusterNetworks(ctx context.Context, q aiapplication.ClusterNetworkQuery) ([]evidence.CCEClusterNetwork, error) {
	if a == nil || a.resources == nil || strings.TrimSpace(q.AccountID) == "" {
		return nil, nil
	}
	rows, err := a.resources.ListCloudResourcesPaged(ctx, assetdomain.CloudResourceFilter{
		IntegrationAccountID: q.AccountID, CloudResourceType: "cce", Region: q.Region, Limit: clusterNetworkListerLimit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]evidence.CCEClusterNetwork, 0, len(rows))
	for _, row := range rows {
		if row.SyncStatus == assetdomain.SyncStatusStale {
			continue
		}
		out = append(out, evidence.ClusterNetworkFromLabels(row.ID, row.Name, row.Labels))
	}
	return out, nil
}
