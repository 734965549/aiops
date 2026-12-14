// 资源使用趋势（批次 W6 收尾；批次 L4b 扩展三指标）：活跃告警压力最高的资源 -> 复用资产资源指标链（W7b 封装）。
// 口径：cpu_util/mem_util/disk_util 三代表指标按目录固定序（资产层单次调用本就全量查询目录，
// 三指标不增查询成本）；无活跃告警时返回空列表（语义"无资源压力"，与降级严格区分）；
// 每资源独立降级不阻塞，资源级未降级时单指标降级只影响对应 series 条目。fake 环境继承观测层降级语义。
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
	Unit     string
	Degraded bool
	Reason   string
	Points   []TrendPoint
}

// TrendPoint 时序点。
type TrendPoint struct {
	Timestamp int64   `json:"timestamp"`
	Value     float64 `json:"value"`
}

// TrendSeries 单指标趋势序列（批次 L4b：cpu/mem/disk 三代表指标）。
type TrendSeries struct {
	Metric      string       `json:"metric"`
	Display     string       `json:"display"`
	Unit        string       `json:"unit"`
	Degraded    bool         `json:"degraded"`
	Reason      string       `json:"reason,omitempty"`
	Points      []TrendPoint `json:"points"`
	LatestValue float64      `json:"latest_value"`
}

// ResourceTrend 单资源趋势。
// 批次 L4b 形状变更：series 数组替代 W6 扁平 points/latest_value/unit——
// 目录缺指标的型别（如 rds 无 disk_util）对应条目缺席而非降级（缺席≠查询失败）。
type ResourceTrend struct {
	ResourceID   string        `json:"resource_id"`
	ResourceName string        `json:"resource_name"`
	ActiveAlerts int           `json:"active_alerts"`
	Degraded     bool          `json:"degraded"`
	Reason       string        `json:"reason,omitempty"`
	Series       []TrendSeries `json:"series"`
}

// trendMetricOrder 三代表指标的目录固定序（契约 §5.1）。
var trendMetricOrder = []string{"cpu_util", "mem_util", "disk_util"}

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
			Series:       []TrendSeries{},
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
		// 批次 L4b：按目录固定序组装 cpu/mem/disk 三指标 series；
		// 目录缺席的型别跳过（缺席≠降级），单指标降级只影响对应条目。
		byMetric := map[string]*AssetMetricItem{}
		for i := range result.Metrics {
			byMetric[result.Metrics[i].Metric] = &result.Metrics[i]
		}
		for _, name := range trendMetricOrder {
			item, ok := byMetric[name]
			if !ok {
				continue
			}
			entry := TrendSeries{
				Metric:   item.Metric,
				Display:  item.Display,
				Unit:     item.Unit,
				Degraded: item.Degraded,
				Reason:   item.Reason,
				Points:   []TrendPoint{},
			}
			if !item.Degraded {
				entry.Points = item.Points
				if len(item.Points) > 0 {
					entry.LatestValue = item.Points[len(item.Points)-1].Value
				}
			}
			trend.Series = append(trend.Series, entry)
		}
		out.Resources = append(out.Resources, trend)
	}
	return out, nil
}
