package application

import (
	"context"
	"fmt"
	"strings"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	execdomain "github.com/734965549/aiops/internal/execution/domain"
)

// DimensionFilter 全局维度筛选（adr-global-context-switcher）：
// 用户主动的视图收窄，与 owner_team 数据范围正交叠加（先权限后筛选）。
// 空值不下发——维度全部为空时语义与无筛选完全一致。
type DimensionFilter struct {
	BusinessLine string
	Environment  string
	Cluster      string
}

func (d DimensionFilter) active() bool {
	return strings.TrimSpace(d.BusinessLine) != "" || strings.TrimSpace(d.Environment) != "" || strings.TrimSpace(d.Cluster) != ""
}

// cacheKey 维度指纹：%q 转义保证值含分隔符时键仍唯一；全空为 "none"。
func (d DimensionFilter) cacheKey() string {
	if !d.active() {
		return "none"
	}
	return fmt.Sprintf("bl:%q,env:%q,cl:%q", d.BusinessLine, d.Environment, d.Cluster)
}

// dimensionStats 装饰器（与 scopedStats 同型）：为告警/执行任务查询统一注入维度过滤，
// 未来新增经此读口的告警/执行查询自动获得维度收窄，不依赖各调用点记忆。
// 维度适用矩阵（adr 决策 1.4 静态表）：
//   - alerts：business_line/environment 原生注入；cluster 无锚点不注入
//   - executions：environment 注入（介体语义近似，契约注明）；business_line/cluster 不注入
//   - assets/changes：签名自带 dims 参数由实现过滤，装饰器透传
//   - incidents/runbooks：无维度锚点不注入
func dimensionStats(stats StatsReader, dims DimensionFilter) StatsReader {
	if stats == nil || !dims.active() {
		return stats
	}
	return dimensionStatsReader{StatsReader: stats, dims: dims}
}

type dimensionStatsReader struct {
	StatsReader
	dims DimensionFilter
}

func (r dimensionStatsReader) CountAlerts(ctx context.Context, filter alertdomain.AlertFilter) (int64, error) {
	return r.StatsReader.CountAlerts(ctx, r.applyAlert(filter))
}

func (r dimensionStatsReader) ListAlerts(ctx context.Context, filter alertdomain.AlertFilter) ([]alertdomain.Alert, error) {
	return r.StatsReader.ListAlerts(ctx, r.applyAlert(filter))
}

func (r dimensionStatsReader) applyAlert(filter alertdomain.AlertFilter) alertdomain.AlertFilter {
	if v := strings.TrimSpace(r.dims.BusinessLine); v != "" {
		filter.BusinessLine = v
	}
	if v := strings.TrimSpace(r.dims.Environment); v != "" {
		filter.Environment = v
	}
	return filter
}

func (r dimensionStatsReader) CountTasks(ctx context.Context, filter execdomain.TaskFilter) (int64, error) {
	return r.StatsReader.CountTasks(ctx, r.applyTask(filter))
}

func (r dimensionStatsReader) ListTasks(ctx context.Context, filter execdomain.TaskFilter) ([]execdomain.Task, error) {
	return r.StatsReader.ListTasks(ctx, r.applyTask(filter))
}

func (r dimensionStatsReader) applyTask(filter execdomain.TaskFilter) execdomain.TaskFilter {
	if v := strings.TrimSpace(r.dims.Environment); v != "" {
		filter.Environment = v
	}
	return filter
}

// 资产/变更签名自带 dims：装饰器覆写为自身维度，保证经装饰读口的查询不可能漏注入。
func (r dimensionStatsReader) CountApplications(ctx context.Context, _ DimensionFilter) (int64, error) {
	return r.StatsReader.CountApplications(ctx, r.dims)
}

func (r dimensionStatsReader) CountResources(ctx context.Context, _ DimensionFilter) (int64, error) {
	return r.StatsReader.CountResources(ctx, r.dims)
}

func (r dimensionStatsReader) ListRecentChanges(ctx context.Context, limit int, _ DimensionFilter) ([]ChangeHint, error) {
	return r.StatsReader.ListRecentChanges(ctx, limit, r.dims)
}
