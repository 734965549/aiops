package asset

import (
	"context"
	"strings"

	aievidence "github.com/734965549/aiops/internal/ai/evidence"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
)

// ELBBackendResourceEnricher 用 CMDB 资产补齐 ELB 后端成员的可读信息：
// 资源业务 ID/名称/类型、同步状态（active/stale/missing）、私网 IP、资源组与 CCE 集群。
// 只读，不跨账号混用资源：优先匹配查询账号；无匹配时才退化取同名云资源。
type ELBBackendResourceEnricher struct {
	resources assetdomain.ResourceRepository
}

func NewELBBackendResourceEnricher(resources assetdomain.ResourceRepository) *ELBBackendResourceEnricher {
	return &ELBBackendResourceEnricher{resources: resources}
}

func (e *ELBBackendResourceEnricher) EnrichELBBackendHealth(ctx context.Context, accountID string, result *aievidence.ELBBackendHealthResult) {
	if e == nil || e.resources == nil || result == nil {
		return
	}
	accountID = strings.TrimSpace(accountID)
	clusterNames := map[string]string{}
	for i := range result.Backends {
		backend := &result.Backends[i]
		instanceID := strings.TrimSpace(backend.InstanceID)
		if instanceID == "" {
			continue
		}
		rows, err := e.resources.ListByCloudResourceID(ctx, instanceID)
		if err == nil {
			if row := pickEnrichResource(rows, accountID, "ecs"); row != nil {
				backend.ResourceID = row.ID
				backend.ResourceName = strings.TrimSpace(row.Name)
				backend.ResourceType = strings.TrimSpace(row.CloudResourceType)
				backend.ResourceStatus = strings.TrimSpace(row.SyncStatus)
				backend.PrivateIP = firstNonEmptyValue(row.PrivateIP, row.Labels["private_ip"])
				backend.ResourceGroupName = strings.TrimSpace(row.Labels["resource_group_name"])
				if clusterID := strings.TrimSpace(row.Labels["tag.CCE-Cluster-ID"]); clusterID != "" {
					backend.ClusterID = clusterID
				}
			}
		}
		if backend.ResourceStatus == "" {
			backend.ResourceStatus = "missing"
		}
		if backend.ClusterID == "" {
			continue
		}
		if name, ok := clusterNames[backend.ClusterID]; ok {
			backend.ClusterName = name
			continue
		}
		var clusterName string
		if rows, err := e.resources.ListByCloudResourceID(ctx, backend.ClusterID); err == nil {
			if row := pickEnrichResource(rows, accountID, "cce"); row != nil {
				clusterName = strings.TrimSpace(row.Name)
			}
		}
		clusterNames[backend.ClusterID] = clusterName
		backend.ClusterName = clusterName
	}
}

func pickEnrichResource(rows []assetdomain.Resource, accountID, resourceType string) *assetdomain.Resource {
	var fallback *assetdomain.Resource
	for i := range rows {
		row := rows[i]
		if resourceType != "" && row.CloudResourceType != "" && !strings.EqualFold(row.CloudResourceType, resourceType) {
			continue
		}
		if accountID != "" && row.IntegrationAccountID == accountID {
			return &row
		}
		if fallback == nil {
			fallback = &row
		}
	}
	return fallback
}

func firstNonEmptyValue(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
