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
}

func NewApplicationCatalogAdapter(apps assetdomain.ApplicationRepository) *ApplicationCatalogAdapter {
	return &ApplicationCatalogAdapter{apps: apps}
}

// SetResources 注入资源仓储（批次 N7 metrics dimensions 真实化）；不注入时
// ListResources 返回空集，巡检按 no_dimension_resources 诚实语义处理。
func (a *ApplicationCatalogAdapter) SetResources(resources assetdomain.ResourceRepository) {
	a.resources = resources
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
// 解决别名层为空时 traces/logs 检查跑空的问题；云容器应用不参与候选。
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
		// 云同步容器应用只是账号归集，不是业务服务，不生成服务候选。
		if strings.HasPrefix(app.ID, "cloud-") {
			continue
		}
		for _, alias := range assetdomain.NormalizeObservabilityServiceNames(app.ObservabilityServiceNames) {
			add(alias, "cmdb_alias", "T3", app.ID)
		}
		add(app.Name, "cmdb_application", "T2", app.ID)
		if len(out) >= maxCandidates {
			break
		}
	}
	return out, nil
}

var _ application.ServiceResolutionPort = (*ApplicationCatalogAdapter)(nil)
