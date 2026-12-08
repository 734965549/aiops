// Package obsmetrics 适配资产资源指标端口到 observability QueryService（批次 W7b）。
// 查询继承观测模块既有的账号解析/能力校验/证据持久化/审计链——资产层不绕过。
package obsmetrics

import (
	"context"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type Adapter struct {
	queries *obsapp.QueryService
}

func NewAdapter(queries *obsapp.QueryService) *Adapter {
	return &Adapter{queries: queries}
}

var _ assetapp.ResourceMetricsQueryPort = (*Adapter)(nil)

func (a *Adapter) QueryResourceMetric(ctx context.Context, userID string, q assetapp.ResourceMetricQueryInput) (*assetapp.ResourceMetricSeries, error) {
	if a == nil || a.queries == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "observability query service is not configured")
	}
	result, err := a.queries.QueryMetrics(ctx, obsapp.Actor{UserID: userID}, domain.MetricQuery{
		AccountID:  q.AccountID,
		Region:     q.Region,
		Namespace:  q.Namespace,
		Metric:     q.Metric,
		Dimensions: q.Dimensions,
		From:       q.From,
		To:         q.To,
	})
	if err != nil {
		return nil, err
	}
	series := &assetapp.ResourceMetricSeries{Metric: q.Metric, Points: []assetapp.MetricPointDTO{}}
	for _, item := range result.Series {
		if series.Unit == "" {
			series.Unit = item.Unit
		}
		for _, point := range item.Points {
			series.Points = append(series.Points, assetapp.MetricPointDTO{
				Timestamp: point.TS, Value: point.Value,
			})
		}
	}
	return series, nil
}

// SearchResourceLogs 实现 ResourceLogsQueryPort（批次 W7d）：
// 继承观测模块账号解析/能力校验/证据持久化/审计链。
func (a *Adapter) SearchResourceLogs(ctx context.Context, userID string, q assetapp.ResourceLogQueryInput) ([]assetapp.ResourceLogEntry, error) {
	if a == nil || a.queries == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "observability query service is not configured")
	}
	result, err := a.queries.SearchLogs(ctx, obsapp.Actor{UserID: userID}, domain.LogQuery{
		AccountID: q.AccountID,
		Service:   q.Service,
		Keyword:   q.Keyword,
		From:      q.From,
		To:        q.To,
		Limit:     q.Limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]assetapp.ResourceLogEntry, 0, len(result.Entries))
	for _, entry := range result.Entries {
		out = append(out, assetapp.ResourceLogEntry{
			Timestamp: entry.Timestamp,
			Level:     entry.Level,
			Service:   entry.Service,
			Message:   entry.Message,
			TraceID:   entry.TraceID,
		})
	}
	return out, nil
}
