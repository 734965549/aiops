package asset

import (
	"context"
	"errors"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
)

// ChangeRelevanceAdapter 把 CMDB 应用/资源/关系能力适配为变更证据的关联解析（步骤 13）：
//   - 告警应用/资源 → 上下游应用集合（same_application/same_resource/dependency 分级）；
//   - 发版服务名 + namespace + cluster → 工作负载资源/应用；以及服务资源 depends_on 告警资源判定。
type ChangeRelevanceAdapter struct {
	apps      assetdomain.ApplicationRepository
	resources assetdomain.ResourceRepository
	relations assetdomain.ResourceRelationRepository
}

func NewChangeRelevanceAdapter(
	apps assetdomain.ApplicationRepository,
	resources assetdomain.ResourceRepository,
	relations assetdomain.ResourceRelationRepository,
) *ChangeRelevanceAdapter {
	return &ChangeRelevanceAdapter{apps: apps, resources: resources, relations: relations}
}

var _ aiapp.RecentChangesContextResolver = (*ChangeRelevanceAdapter)(nil)
var _ aiapp.RecentChangesReleaseResolver = (*ChangeRelevanceAdapter)(nil)

// ResolveRecentChangesContext 解析告警应用/资源与上下游应用集合。
// 缺失（应用/资源不存在）按无上下文继续，不阻断证据采集。
func (a *ChangeRelevanceAdapter) ResolveRecentChangesContext(ctx context.Context, applicationID, resourceID string) (*aiapp.RecentChangesContext, error) {
	if a == nil || a.apps == nil || a.resources == nil {
		return nil, nil
	}
	out := &aiapp.RecentChangesContext{
		ApplicationID: strings.TrimSpace(applicationID),
		ResourceID:    strings.TrimSpace(resourceID),
	}
	var app *assetdomain.Application
	if out.ApplicationID != "" {
		loaded, err := a.apps.GetByID(ctx, out.ApplicationID)
		if err != nil && !errors.Is(err, assetdomain.ErrNotFound) {
			return nil, err
		}
		app = loaded
	}
	var resource *assetdomain.Resource
	if out.ResourceID != "" {
		loaded, err := a.resources.GetByID(ctx, out.ResourceID)
		if err != nil && !errors.Is(err, assetdomain.ErrNotFound) {
			return nil, err
		}
		resource = loaded
	}
	// 告警无应用关联但资源登记在应用下：用资源归属应用补齐应用上下文（步骤 13）。
	if app == nil && resource != nil && strings.TrimSpace(resource.ApplicationID) != "" {
		loaded, err := a.apps.GetByID(ctx, strings.TrimSpace(resource.ApplicationID))
		if err != nil && !errors.Is(err, assetdomain.ErrNotFound) {
			return nil, err
		}
		app = loaded
	}
	if app != nil {
		out.ApplicationID = app.ID
		out.ApplicationName = app.Name
		out.Environment = strings.TrimSpace(app.Environment)
	}
	if resource != nil {
		out.ResourceName = resource.Name
		if out.ResourceID == "" {
			out.ResourceID = resource.ID
		}
		if out.Environment == "" {
			out.Environment = strings.TrimSpace(resource.Labels["environment"])
		}
	}
	if a.relations == nil {
		return out, nil
	}
	seed := make([]string, 0, 8)
	seedSet := map[string]bool{}
	addSeed := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seedSet[id] {
			seedSet[id] = true
			seed = append(seed, id)
		}
	}
	addSeed(out.ResourceID)
	if app != nil {
		if rows, err := a.resources.ListByApplicationID(ctx, app.ID); err != nil {
			return nil, err
		} else {
			for _, row := range rows {
				addSeed(row.ID)
			}
		}
	}
	if len(seed) == 0 {
		return out, nil
	}
	relations, err := a.relations.ListByResourceIDs(ctx, seed)
	if err != nil {
		return nil, err
	}
	otherIDs := map[string]bool{}
	for _, relation := range relations {
		for _, id := range []string{relation.SourceResourceID, relation.TargetResourceID} {
			if !seedSet[id] {
				otherIDs[id] = true
			}
		}
	}
	names := map[string]string{}
	for id := range otherIDs {
		other, getErr := a.resources.GetByID(ctx, id)
		if getErr != nil || other == nil {
			continue
		}
		relatedAppID := strings.TrimSpace(other.ApplicationID)
		if relatedAppID == "" || relatedAppID == out.ApplicationID {
			continue
		}
		if _, exists := names[relatedAppID]; exists {
			continue
		}
		names[relatedAppID] = ""
		if relatedApp, appErr := a.apps.GetByID(ctx, relatedAppID); appErr == nil && relatedApp != nil {
			names[relatedAppID] = relatedApp.Name
		}
		out.RelatedApplicationIDs = append(out.RelatedApplicationIDs, relatedAppID)
	}
	out.RelatedApplicationNames = names
	return out, nil
}

// ResolveReleaseService 按服务名 + namespace + cluster 唯一解析发版事件对应的工作负载资源；
// 多候选/缺失返回 nil（不猜测），由调用方按 time_only 或跳过保守处理。
func (a *ChangeRelevanceAdapter) ResolveReleaseService(ctx context.Context, serviceName, namespace, clusterID string) (*aiapp.RecentChangesReleaseService, error) {
	if a == nil || a.resources == nil {
		return nil, nil
	}
	serviceName = strings.TrimSpace(serviceName)
	if serviceName == "" {
		return nil, nil
	}
	rows, err := a.resources.ListByExactNames(ctx, []string{serviceName})
	if err != nil {
		return nil, err
	}
	candidates := make([]assetdomain.Resource, 0, len(rows))
	clusterID = strings.TrimSpace(clusterID)
	namespace = strings.TrimSpace(namespace)
	for _, row := range rows {
		if row.SyncStatus == assetdomain.SyncStatusStale {
			continue
		}
		if clusterID != "" {
			if rowCluster := strings.TrimSpace(row.Labels["cluster_id"]); rowCluster != "" && rowCluster != clusterID {
				continue
			}
		}
		rowNS := strings.TrimSpace(row.Namespace)
		if rowNS == "" {
			rowNS = strings.TrimSpace(row.Labels["namespace"])
		}
		if namespace != "" && rowNS != "" && rowNS != namespace {
			continue
		}
		candidates = append(candidates, row)
	}
	if len(candidates) != 1 {
		return nil, nil
	}
	row := candidates[0]
	out := &aiapp.RecentChangesReleaseService{ResourceID: row.ID, ApplicationID: row.ApplicationID}
	if row.ApplicationID != "" && a.apps != nil {
		if app, appErr := a.apps.GetByID(ctx, row.ApplicationID); appErr == nil && app != nil {
			out.ApplicationName = app.Name
		}
	}
	return out, nil
}

// ReleaseDependsOnResource 判定服务资源是否存在指向告警资源的 depends_on 关系（含 ai_auto/T3 观测边）。
func (a *ChangeRelevanceAdapter) ReleaseDependsOnResource(ctx context.Context, serviceResourceID, targetResourceID string) (bool, error) {
	if a == nil || a.relations == nil {
		return false, nil
	}
	serviceResourceID = strings.TrimSpace(serviceResourceID)
	targetResourceID = strings.TrimSpace(targetResourceID)
	if serviceResourceID == "" || targetResourceID == "" {
		return false, nil
	}
	relations, err := a.relations.ListByResourceIDs(ctx, []string{serviceResourceID})
	if err != nil {
		return false, err
	}
	for _, relation := range relations {
		if relation.SourceResourceID == serviceResourceID &&
			relation.TargetResourceID == targetResourceID &&
			relation.RelationType == assetdomain.RelationDependsOn {
			return true, nil
		}
	}
	return false, nil
}
