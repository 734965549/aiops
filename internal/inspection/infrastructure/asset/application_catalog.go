// Package asset 适配 Asset 应用注册表，供 Inspection 校验 scope.application_ids。
package asset

import (
	"context"
	"strings"

	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/internal/inspection/application"
)

// ApplicationCatalogAdapter 将 Asset ApplicationRepository 适配为 ApplicationCatalogPort。
type ApplicationCatalogAdapter struct {
	apps      assetdomain.ApplicationRepository
	resources assetdomain.ResourceRepository
	relations assetdomain.ResourceRelationRepository
}

func NewApplicationCatalogAdapter(apps assetdomain.ApplicationRepository) *ApplicationCatalogAdapter {
	return &ApplicationCatalogAdapter{apps: apps}
}

// SetResources 注入资源仓储（批次 N7 metrics dimensions 真实化）；不注入时
// ListResources 返回空集，巡检按 no_dimension_resources 诚实语义处理。
func (a *ApplicationCatalogAdapter) SetResources(resources assetdomain.ResourceRepository) {
	a.resources = resources
}

// SetRelations 注入资源关系仓储：服务候选解析按 T1+ depends_on 依赖补充来源应用/
// 资源候选（与告警侧 ResolveObservabilityServiceCandidates 同源），T0 假设边不参与。
func (a *ApplicationCatalogAdapter) SetRelations(relations assetdomain.ResourceRelationRepository) {
	a.relations = relations
}

// ListResources 实现 application.ResourceCatalogPort：只透出维度构造所需最小字段，
// cloud_resource_id 为空的资源由调用方过滤（无法定位云侧实体，不得臆造维度）。
func (a *ApplicationCatalogAdapter) ListResources(ctx context.Context, applicationID string) ([]application.ApplicationResourceView, error) {
	if a == nil || a.resources == nil {
		return nil, nil
	}
	resources, err := a.resources.ListByApplicationID(ctx, applicationID)
	if err != nil {
		return nil, err
	}
	out := make([]application.ApplicationResourceView, 0, len(resources))
	for _, r := range resources {
		out = append(out, application.ApplicationResourceView{
			ResourceID:      r.ID,
			CloudResourceID: r.CloudResourceID,
			ResourceType:    r.ResourceType,
		})
	}
	return out, nil
}

func (a *ApplicationCatalogAdapter) ExistsByID(ctx context.Context, applicationID string) (bool, error) {
	if a == nil || a.apps == nil {
		return false, nil
	}
	return a.apps.ExistsByID(ctx, applicationID)
}

// GetByID 返回应用的证据范围视图；未验证别名层按 asset 域契约不透出。
func (a *ApplicationCatalogAdapter) GetByID(ctx context.Context, applicationID string) (*application.ApplicationInfo, error) {
	if a == nil || a.apps == nil {
		return nil, nil
	}
	app, err := a.apps.GetByID(ctx, applicationID)
	if err != nil || app == nil {
		return nil, err
	}
	return &application.ApplicationInfo{
		ApplicationID:             app.ID,
		Name:                      app.Name,
		ObservabilityServiceNames: append([]string{}, app.ObservabilityServiceNames...),
	}, nil
}

// ResolveServiceCandidates 实现 application.ServiceResolutionPort：
// 在已验证观测别名之外补充业务应用名候选（T2，只用于只读取证查询），
// 以及该应用资源 T1+ depends_on 依赖来源的应用/资源候选（与告警侧同源），
// 解决别名层为空时 traces/logs 检查跑空的问题；云容器应用自身不生成服务候选。
func (a *ApplicationCatalogAdapter) ResolveServiceCandidates(ctx context.Context, q application.ServiceResolutionQuery) ([]application.ServiceCandidate, error) {
	if a == nil || a.apps == nil {
		return nil, nil
	}
	const maxCandidates = 8
	out := make([]application.ServiceCandidate, 0, maxCandidates)
	seen := map[string]bool{}
	add := func(name, source, trustLevel, appID string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] || len(out) >= maxCandidates {
			return
		}
		seen[name] = true
		out = append(out, application.ServiceCandidate{
			Name: name, Source: source, TrustLevel: trustLevel, ApplicationID: appID,
		})
	}
	for _, appID := range q.ApplicationIDs {
		appID = strings.TrimSpace(appID)
		if appID == "" {
			continue
		}
		app, err := a.apps.GetByID(ctx, appID)
		if err != nil || app == nil {
			continue
		}
		// 云同步容器应用只是账号归集，不是业务服务，不生成服务候选；
		// 但仍可经其资源依赖找到业务来源应用。
		if !strings.HasPrefix(app.ID, "cloud-") {
			for _, alias := range assetdomain.NormalizeObservabilityServiceNames(app.ObservabilityServiceNames) {
				add(alias, "cmdb_alias", "T3", app.ID)
			}
			add(app.Name, "cmdb_application", "T2", app.ID)
		}
		a.addDependencyCandidates(ctx, app, add, func() bool { return len(out) >= maxCandidates })
		if len(out) >= maxCandidates {
			break
		}
	}
	return out, nil
}

// addDependencyCandidates 按应用资源的 T1+ depends_on 依赖补充来源侧候选。
// 与告警侧 ResolveObservabilityServiceCandidates 同口径：T0 假设边排除，
// 来源应用为云容器应用时不生成候选，来源资源名作为 cmdb_resource 候选保留。
func (a *ApplicationCatalogAdapter) addDependencyCandidates(
	ctx context.Context,
	app *assetdomain.Application,
	add func(name, source, trustLevel, appID string),
	full func() bool,
) {
	if a.resources == nil || a.relations == nil || app == nil {
		return
	}
	owned, err := a.resources.ListByApplicationID(ctx, app.ID)
	if err != nil || len(owned) == 0 {
		return
	}
	ids := make([]string, 0, len(owned))
	ownedIDs := make(map[string]bool, len(owned))
	for _, resource := range owned {
		if resource.ID == "" {
			continue
		}
		ids = append(ids, resource.ID)
		ownedIDs[resource.ID] = true
	}
	if len(ids) == 0 {
		return
	}
	relations, err := a.relations.ListByResourceIDs(ctx, ids)
	if err != nil {
		return
	}
	seenSource := map[string]bool{}
	for _, relation := range relations {
		if relation.RelationType != assetdomain.RelationDependsOn {
			continue
		}
		if !ownedIDs[relation.TargetResourceID] || ownedIDs[relation.SourceResourceID] || seenSource[relation.SourceResourceID] {
			continue
		}
		trust := relation.TrustLevel
		if !assetdomain.IsTrustLevel(trust) {
			trust = assetdomain.DefaultTrustForRelationOrigin(relation.Origin)
		}
		if trust == assetdomain.TrustT0 {
			continue
		}
		seenSource[relation.SourceResourceID] = true
		source, loadErr := a.resources.GetByID(ctx, relation.SourceResourceID)
		if loadErr != nil || source == nil {
			continue
		}
		sourceApp, appErr := a.apps.GetByID(ctx, source.ApplicationID)
		if appErr != nil || sourceApp == nil || strings.HasPrefix(sourceApp.ID, "cloud-") {
			continue
		}
		for _, alias := range assetdomain.NormalizeObservabilityServiceNames(sourceApp.ObservabilityServiceNames) {
			add(alias, "cmdb_alias", trust, sourceApp.ID)
		}
		add(sourceApp.Name, "cmdb_application", trust, sourceApp.ID)
		add(source.Name, "cmdb_resource", trust, sourceApp.ID)
		if full != nil && full() {
			return
		}
	}
}

var _ application.ServiceResolutionPort = (*ApplicationCatalogAdapter)(nil)
