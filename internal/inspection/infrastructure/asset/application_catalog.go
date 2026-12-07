// Package asset 适配 Asset 应用注册表，供 Inspection 校验 scope.application_ids。
package asset

import (
	"context"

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
