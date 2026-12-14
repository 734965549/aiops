// 资源指标查询编排（批次 W7b）：资源 -> 集成账号/指标命名解析 -> 观测查询端口。
// 证据链口径：指标目录只覆盖有 provider 先例的映射（华为云 CES 命名），
// 未映射资源类型/缺集成账号/查询失败全部显式降级，绝不猜测或留空静默。
package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// ResourceMetricsQueryPort 观测指标查询端口（由 observability QueryService 适配实现）。
type ResourceMetricsQueryPort interface {
	QueryResourceMetric(ctx context.Context, userID string, q ResourceMetricQueryInput) (*ResourceMetricSeries, error)
}

// ResourceMetricQueryInput 跨模块端口入参（独立于 observability 内部模型）。
type ResourceMetricQueryInput struct {
	AccountID  string
	Region     string
	Namespace  string
	Metric     string
	Dimensions map[string]string
	From       int64
	To         int64
}

// ResourceMetricSeries 归一化时序输出。
type ResourceMetricSeries struct {
	Metric string           `json:"metric"`
	Unit   string           `json:"unit"`
	Points []MetricPointDTO `json:"points"`
}

// MetricPointDTO 单个数据点。
type MetricPointDTO struct {
	Timestamp int64   `json:"timestamp"`
	Value     float64 `json:"value"`
}

// resourceMetricSpec 指标目录条目。
type resourceMetricSpec struct {
	Namespace    string
	Metric       string
	DimensionKey string
	Display      string
	Unit         string
}

// resourceMetricCatalog 云资源类型 -> 指标目录（华为云 CES 命名口径，与 fake provider 先例一致）。
// 新增映射必须有对应 provider 实际验证，不得臆造命名。
var resourceMetricCatalog = map[string][]resourceMetricSpec{
	"ecs": {
		{Namespace: "SYS.ECS", Metric: "cpu_util", DimensionKey: "instance_id", Display: "CPU 使用率", Unit: "Percent"},
		{Namespace: "SYS.ECS", Metric: "mem_util", DimensionKey: "instance_id", Display: "内存使用率", Unit: "Percent"},
		{Namespace: "SYS.ECS", Metric: "disk_util", DimensionKey: "instance_id", Display: "磁盘使用率", Unit: "Percent"},
	},
	"rds": {
		{Namespace: "SYS.RDS", Metric: "cpu_util", DimensionKey: "rds_instance_id", Display: "CPU 使用率", Unit: "Percent"},
		{Namespace: "SYS.RDS", Metric: "mem_util", DimensionKey: "rds_instance_id", Display: "内存使用率", Unit: "Percent"},
	},
}

// ResourceMetricResult 单指标结果； degraded 语义——失败不阻塞其它指标。
type ResourceMetricResult struct {
	Display  string                `json:"display"`
	Metric   string                `json:"metric"`
	Unit     string                `json:"unit"`
	Degraded bool                  `json:"degraded"`
	Reason   string                `json:"reason,omitempty"`
	Series   *ResourceMetricSeries `json:"series,omitempty"`
}

// ResourceMetricsResult 端点响应。
type ResourceMetricsResult struct {
	ResourceID string                 `json:"resource_id"`
	Window     string                 `json:"window"`
	Degraded   bool                   `json:"degraded"`
	Reason     string                 `json:"reason,omitempty"`
	Metrics    []ResourceMetricResult `json:"metrics"`
}

var resourceMetricsWindows = map[string]time.Duration{
	"1h":  time.Hour,
	"6h":  6 * time.Hour,
	"24h": 24 * time.Hour,
}

// queryResourceMetricsCore 单资源目录解析与逐指标查询（批次 K6 提取共享核心，应用聚合复用）。
// 返回 (metrics, degraded, reason)；degraded=true 时 metrics 为 nil——行级/整体降级同语义。
func (s *AssetService) queryResourceMetricsCore(ctx context.Context, userID string, resource *domain.Resource, dur time.Duration) ([]ResourceMetricResult, bool, string) {
	if resource.IntegrationAccountID == "" || resource.CloudResourceID == "" {
		return nil, true, "no_integration_binding"
	}
	specs, ok := resourceMetricCatalog[strings.ToLower(strings.TrimSpace(resource.CloudResourceType))]
	if !ok || len(specs) == 0 {
		return nil, true, "unmapped_resource_type"
	}

	now := time.Now()
	from := now.Add(-dur).Unix()
	to := now.Unix()
	metrics := make([]ResourceMetricResult, 0, len(specs))
	for _, spec := range specs {
		item := ResourceMetricResult{Display: spec.Display, Metric: spec.Metric, Unit: spec.Unit}
		series, err := s.metricsQuery.QueryResourceMetric(ctx, userID, ResourceMetricQueryInput{
			AccountID:  resource.IntegrationAccountID,
			Region:     resource.Region,
			Namespace:  spec.Namespace,
			Metric:     spec.Metric,
			Dimensions: map[string]string{spec.DimensionKey: resource.CloudResourceID},
			From:       from,
			To:         to,
		})
		if err != nil {
			item.Degraded = true
			item.Reason = "query_failed"
		} else {
			item.Series = series
		}
		metrics = append(metrics, item)
	}
	return metrics, false, ""
}

// resourceMetricsQueryable 资源是否具备指标可查询性（云坐标 + 目录映射）——应用聚合排序用。
func resourceMetricsQueryable(resource *domain.Resource) bool {
	if resource.IntegrationAccountID == "" || resource.CloudResourceID == "" {
		return false
	}
	specs, ok := resourceMetricCatalog[strings.ToLower(strings.TrimSpace(resource.CloudResourceType))]
	return ok && len(specs) > 0
}

// QueryResourceMetrics 解析资源坐标并按目录逐指标查询；整体不可查询时 Degraded=true 且 Metrics 为空。
func (s *AssetService) QueryResourceMetrics(ctx context.Context, userID, resourceID, window string) (*ResourceMetricsResult, error) {
	if s == nil || s.resources == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	if s.metricsQuery == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "resource metrics query is not enabled")
	}
	window = strings.TrimSpace(window)
	if window == "" {
		window = "1h"
	}
	dur, ok := resourceMetricsWindows[window]
	if !ok {
		return nil, apperr.New(apperr.CodeInvalidArgument, "invalid window; allowed: 1h/6h/24h")
	}
	out := &ResourceMetricsResult{ResourceID: resourceID, Window: window, Metrics: []ResourceMetricResult{}}

	resource, err := s.resources.GetByID(ctx, strings.TrimSpace(resourceID))
	if err != nil {
		return nil, wrapAssetError(err, "load resource failed")
	}
	metrics, degraded, reason := s.queryResourceMetricsCore(ctx, userID, resource, dur)
	out.Metrics = metrics
	out.Degraded = degraded
	out.Reason = reason
	if out.Metrics == nil {
		out.Metrics = []ResourceMetricResult{}
	}
	return out, nil
}
