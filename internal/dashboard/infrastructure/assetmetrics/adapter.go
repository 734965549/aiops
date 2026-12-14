// Package assetmetrics 适配资产资源指标服务到 Dashboard 趋势窄端口（批次 W6 收尾）。
package assetmetrics

import (
	"context"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	dashapp "github.com/734965549/aiops/internal/dashboard/application"
)

type Adapter struct {
	assets *assetapp.AssetService
}

func NewAdapter(assets *assetapp.AssetService) *Adapter {
	return &Adapter{assets: assets}
}

var _ dashapp.AssetMetricsPort = (*Adapter)(nil)

func (a *Adapter) QueryResourceMetrics(ctx context.Context, userID, resourceID, window string) (*dashapp.AssetMetricsResult, error) {
	if a == nil || a.assets == nil {
		return nil, nil
	}
	result, err := a.assets.QueryResourceMetrics(ctx, userID, resourceID, window)
	if err != nil || result == nil {
		return nil, err
	}
	out := &dashapp.AssetMetricsResult{
		Degraded: result.Degraded,
		Reason:   result.Reason,
		Metrics:  make([]dashapp.AssetMetricItem, 0, len(result.Metrics)),
	}
	for _, item := range result.Metrics {
		converted := dashapp.AssetMetricItem{
			Display: item.Display, Metric: item.Metric, Unit: item.Unit,
			Degraded: item.Degraded, Reason: item.Reason,
		}
		if item.Series != nil {
			for _, point := range item.Series.Points {
				converted.Points = append(converted.Points, dashapp.TrendPoint{
					Timestamp: point.Timestamp, Value: point.Value,
				})
			}
		}
		out.Metrics = append(out.Metrics, converted)
	}
	return out, nil
}
