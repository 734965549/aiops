// 资源使用趋势（批次 W6 收尾）：活跃告警压力最高的资源 -> 复用资产资源指标链（W7b 封装）。
// 口径：只覆盖 cpu_util 单代表指标控制查询成本；无活跃告警时返回空列表（语义"无资源压力"，
// 与降级严格区分）；每资源独立降级不阻塞。fake 环境继承观测层降级语义。
package application

import (
	"context"
	"sort"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
)

const (
	maxTrendResources  = 3
	trendAlertScanSize = 100
)

// AssetMetricsPort 资产资源指标端口（asset application QueryResourceMetrics 的窄接口）。
type AssetMetricsPort interface {
	QueryResourceMetrics(ctx context.Context, userID, resourceID, window string) (*AssetMetricsResult, error)
}

// AssetMetricsResult 端口返回形状（与资产层响应结构对齐的窄拷贝）。
type AssetMetricsResult struct {
	Degraded bool
	Reason   string
	Metrics  []AssetMetricItem
}

// AssetMetricItem 单指标结果。
type AssetMetricItem struct {
	Display  string
	Metric   string
	Degraded bool
	Points   []TrendPoint
}

// TrendPoint 时序点。
type TrendPoint struct {
	Timestamp int64   `json:"timestamp"`
	Value     float64 `json:"value"`
}

// ResourceTrend 单资源趋势。
type ResourceTrend struct {
	ResourceID   string       `json:"resource_id"`
	ResourceName string       `json:"resource_name"`
	ActiveAlerts int          `json:"active_alerts"`
	Degraded     bool         `json:"degraded"`
	Reason       string       `json:"reason,omitempty"`
	Points       []TrendPoint `json:"points"`
	LatestValue  float64      `json:"latest_value"`
	Unit         string       `json:"unit"`
}

// ResourceTrendsResult 端点响应。
type ResourceTrendsResult struct {
	Window    string          `json:"window"`
	Resources []ResourceTrend `json:"resources"`
}

// TrendsService 资源使用趋势编排。
type TrendsService struct {
	stats          StatsReader
	metrics        AssetMetricsPort
	ownerTeamScope OwnerTeamScopeResolver
}

// NewTrendsService 构造服务；metrics nil 时端点 503（装配缺失）。
func NewTrendsService(stats StatsReader, metrics AssetMetricsPort) *TrendsService {
	return &TrendsService{stats: stats, metrics: metrics}
}

// SetOwnerTeamScopeResolver 注入数据范围解析端口（批次 2）；未注入不过滤。
func (s *TrendsService) SetOwnerTeamScopeResolver(resolver OwnerTeamScopeResolver) {
	s.ownerTeamScope = resolver
}

// GetResourceTrends 聚合活跃告警 Top-N 资源的 CPU 使用率趋势。
// dims 全局维度筛选（adr-global-context-switcher）：告警压力 Top-N 输入按维度收窄
// （alerts 原生 business_line/environment；cluster 无锚点不影响——静态矩阵如实标注）。
func (s *TrendsService) GetResourceTrends(ctx context.Context, userID string, dims DimensionFilter) (*ResourceTrendsResult, error) {
	out := &ResourceTrendsResult{Window: "6h", Resources: []ResourceTrend{}}
	if s == nil || s.stats == nil || s.metrics == nil {
		return out, nil
	}
	// 批次 2：告警 Top-N 输入按数据范围收窄；解析失败按空趋势降级（不放宽可见性）。
	scope, scopeErr := resolveOwnerTeamScope(ctx, s.ownerTeamScope, userID)
	if scopeErr != nil {
		return out, nil
	}
	stats := dimensionStats(scopedStats(s.stats, scope), dims)
	alerts, err := stats.ListAlerts(ctx, alertdomain.AlertFilter{
		ActiveOnly: true,
		Limit:      trendAlertScanSize,
	})
	if err != nil {
		return out, nil
	}
	// 按资源计数活跃告警，取 Top-N（确定性排序：计数降序 + 资源 ID 字典序稳定次序）。
	counts := map[string]int{}
	names := map[string]string{}
	for _, row := range alerts {
		if row.ResourceID == "" {
			continue
		}
		counts[row.ResourceID]++
		if row.ResourceName != "" {
			names[row.ResourceID] = row.ResourceName
		}
	}
	type kv struct {
		id    string
		count int
	}
	ranked := make([]kv, 0, len(counts))
	for id, count := range counts {
		ranked = append(ranked, kv{id, count})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].count != ranked[j].count {
			return ranked[i].count > ranked[j].count
		}
		return ranked[i].id < ranked[j].id
	})
	if len(ranked) > maxTrendResources {
		ranked = ranked[:maxTrendResources]
	}

	for _, item := range ranked {
		trend := ResourceTrend{
			ResourceID:   item.id,
			ResourceName: names[item.id],
			ActiveAlerts: item.count,
			Points:       []TrendPoint{},
		}
		if trend.ResourceName == "" {
			trend.ResourceName = item.id
		}
		result, err := s.metrics.QueryResourceMetrics(ctx, userID, item.id, "6h")
		if err != nil || result == nil {
			trend.Degraded = true
			trend.Reason = "query_failed"
			out.Resources = append(out.Resources, trend)
			continue
		}
		if result.Degraded {
			trend.Degraded = true
			trend.Reason = result.Reason
			out.Resources = append(out.Resources, trend)
			continue
		}
		// 只取 cpu_util（成本与信息密度权衡，口径入契约）。
		var cpu *AssetMetricItem
		for i := range result.Metrics {
			if result.Metrics[i].Metric == "cpu_util" && !result.Metrics[i].Degraded {
				cpu = &result.Metrics[i]
				break
			}
		}
		if cpu == nil {
			trend.Degraded = true
			trend.Reason = "query_failed"
			out.Resources = append(out.Resources, trend)
			continue
		}
		trend.Points = cpu.Points
		trend.Unit = "Percent"
		if len(cpu.Points) > 0 {
			trend.LatestValue = cpu.Points[len(cpu.Points)-1].Value
		}
		out.Resources = append(out.Resources, trend)
	}
	return out, nil
}
