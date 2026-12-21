package asset

import (
	"context"
	"strings"

	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 集群坐标适配器（K8s 工作负载事件/rollout 切片）：把 CMDB 集群资源业务 ID
// 解析为 CCE Kubernetes API 寻址坐标（云集群 ID/区域/归属账号）。
// 结构化满足 aiobs.K8sClusterCoordinateLookup（消费方小接口，装配层注入）。

// clusterResourceGetter 是适配器依赖的最小 asset 仓储面。
type clusterResourceGetter interface {
	GetByID(ctx context.Context, id string) (*assetdomain.Resource, error)
}

// ClusterCoordinateAdapter 按资源业务 ID 读取 CMDB 云同步资源并投影寻址坐标。
type ClusterCoordinateAdapter struct {
	resources clusterResourceGetter
}

func NewClusterCoordinateAdapter(resources clusterResourceGetter) *ClusterCoordinateAdapter {
	return &ClusterCoordinateAdapter{resources: resources}
}

// LookupClusterCoordinates 解析集群坐标：只接受 cloud_sync 来源的 cce 资源；
// 其它类型/来源的行不是可寻址集群，按未找到处理（防止把任意资源 ID 当成集群寻址）。
func (a *ClusterCoordinateAdapter) LookupClusterCoordinates(ctx context.Context, clusterResourceID string) (cloudClusterID, region, accountID string, err error) {
	if a == nil || a.resources == nil || strings.TrimSpace(clusterResourceID) == "" {
		return "", "", "", apperr.New(apperr.CodeInvalidArgument, "cluster resource id is required")
	}
	row, err := a.resources.GetByID(ctx, strings.TrimSpace(clusterResourceID))
	if err != nil {
		return "", "", "", err
	}
	if row == nil || row.CloudResourceType != "cce" || row.Source != "cloud_sync" || strings.TrimSpace(row.CloudResourceID) == "" {
		return "", "", "", apperr.New(apperr.CodeNotFound, "cce cluster resource not found")
	}
	return row.CloudResourceID, row.Region, row.IntegrationAccountID, nil
}
