// 应用指标聚合查询编排（批次 K6）：应用 -> 枚举归属资源 -> 逐资源复用指标目录链。
// v1 范围为资源指标聚合（非 APM RED 语义）——口径见 ops/cloud-observability-contract.md
// 「应用指标聚合查询」：全部归属资源入行不静默丢弃，可查询资源排前，上限 10 行成本控制。
package application

import (
	"context"
	"sort"
	"strings"

	apperr "github.com/734965549/aiops/pkg/errors"
)

// maxApplicationMetricResources 应用聚合行数上限——最坏成本为行数 x 目录指标数次串行观测查询。
const maxApplicationMetricResources = 10

// ApplicationResourceMetricsRow 应用聚合单资源行。
type ApplicationResourceMetricsRow struct {
	ResourceID        string                 `json:"resource_id"`
	ResourceName      string                 `json:"resource_name"`
	ResourceType      string                 `json:"resource_type"`
	CloudResourceType string                 `json:"cloud_resource_type,omitempty"`
	Degraded          bool                   `json:"degraded"`
	Reason            string                 `json:"reason,omitempty"`
	Metrics           []ResourceMetricResult `json:"metrics"`
}

// ApplicationMetricsResult 应用指标聚合端点响应。
type ApplicationMetricsResult struct {
	ApplicationID      string                          `json:"application_id"`
	Window             string                          `json:"window"`
	Degraded           bool                            `json:"degraded"`
	Reason             string                          `json:"reason,omitempty"`
	TruncatedResources bool                            `json:"truncated_resources"`
	Resources          []ApplicationResourceMetricsRow `json:"resources"`
}

// QueryApplicationMetrics 枚举应用归属资源并逐资源聚合指标；应用不存在返回 404（错误而非降级）。
func (s *AssetService) QueryApplicationMetrics(ctx context.Context, userID, applicationID, window string) (*ApplicationMetricsResult, error) {
	if s == nil || s.apps == nil || s.resources == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	if s.metricsQuery == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "application metrics query is not enabled")
	}
	window = strings.TrimSpace(window)
	if window == "" {
		window = "1h"
	}
	dur, ok := resourceMetricsWindows[window]
	if !ok {
		return nil, apperr.New(apperr.CodeInvalidArgument, "invalid window; allowed: 1h/6h/24h")
	}
	out := &ApplicationMetricsResult{ApplicationID: applicationID, Window: window, Resources: []ApplicationResourceMetricsRow{}}

	if _, err := s.apps.GetByID(ctx, strings.TrimSpace(applicationID)); err != nil {
		return nil, wrapAssetError(err, "load application failed")
	}
	resources, err := s.resources.ListByApplicationID(ctx, strings.TrimSpace(applicationID))
	if err != nil {
		return nil, wrapAssetError(err, "list application resources failed")
	}
	if len(resources) == 0 {
		out.Degraded = true
		out.Reason = "no_resources"
		return out, nil
	}

	// 确定性排序：可查询资源（云坐标+目录映射）排前，同组内按 resource_id 字典序——
	// 截断时优先保留有数据行，排序本身不依赖查询结果因此稳定。
	sort.Slice(resources, func(i, j int) bool {
		qi, qj := resourceMetricsQueryable(&resources[i]), resourceMetricsQueryable(&resources[j])
		if qi != qj {
			return qi
		}
		return resources[i].ID < resources[j].ID
	})
	if len(resources) > maxApplicationMetricResources {
		resources = resources[:maxApplicationMetricResources]
		out.TruncatedResources = true
	}

	for i := range resources {
		resource := resources[i]
		row := ApplicationResourceMetricsRow{
			ResourceID:        resource.ID,
			ResourceName:      resource.Name,
			ResourceType:      resource.ResourceType,
			CloudResourceType: resource.CloudResourceType,
			Metrics:           []ResourceMetricResult{},
		}
		metrics, degraded, reason := s.queryResourceMetricsCore(ctx, userID, &resource, dur)
		row.Degraded = degraded
		row.Reason = reason
		if metrics != nil {
			row.Metrics = metrics
		}
		out.Resources = append(out.Resources, row)
	}
	return out, nil
}
