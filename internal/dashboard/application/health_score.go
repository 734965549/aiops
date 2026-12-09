// 健康评分模型（批次 W6）：确定性规则，口径见 ops/dashboard-contract.md。
// 不臆造依赖拓扑/容量指标——只使用可查证的平台内实时计数。
package application

import (
	"context"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
)

// 评分规则（与契约同步维护，改动必须同步文档）：
//
//	100 起评；
//	活跃 P0 告警每条 -15（合计上限 -45）；
//	活跃 P1 告警每条 -8（合计上限 -24）；
//	其它活跃告警（p2/p3/info）每条 -2（合计上限 -10）；
//	开放中（open/mitigating）P0/P1 事件每个 -10（合计上限 -20）；
//	下限 0。任一输入块查询失败时 score=-1 且 ScoreDegraded=true（"不可评"与真实低分可区分）。
const (
	scoreP0AlertPenalty    = 15
	scoreP0AlertCap        = 45
	scoreP1AlertPenalty    = 8
	scoreP1AlertCap        = 24
	scoreOtherAlertPenalty = 2
	scoreOtherAlertCap     = 10
	scoreIncidentPenalty   = 10
	scoreIncidentCap       = 20
)

func penalty(count int64, each, cap int) int {
	total := int(count) * each
	if total > cap {
		return cap
	}
	return total
}

// computeHealthScore 汇总评分输入并计算得分；任一输入失败返回 (-1, true)。
// stats 由调用方按数据范围包装后传入（批次 2：告警输入块随归属收窄）。
func (s *SummaryService) computeHealthScore(ctx context.Context, stats StatsReader) (int, bool) {
	p0, err := stats.CountAlerts(ctx, alertFilterSeverity("p0"))
	if err != nil {
		return -1, true
	}
	p1, err := stats.CountAlerts(ctx, alertFilterSeverity("p1"))
	if err != nil {
		return -1, true
	}
	others, err := stats.CountAlerts(ctx, alertFilterOtherSeverities())
	if err != nil {
		return -1, true
	}
	incidents, err := stats.CountIncidentsByStatus(ctx, []string{"open", "mitigating"})
	if err != nil {
		return -1, true
	}
	score := 100 -
		penalty(p0, scoreP0AlertPenalty, scoreP0AlertCap) -
		penalty(p1, scoreP1AlertPenalty, scoreP1AlertCap) -
		penalty(others, scoreOtherAlertPenalty, scoreOtherAlertCap) -
		penalty(incidents, scoreIncidentPenalty, scoreIncidentCap)
	if score < 0 {
		score = 0
	}
	return score, false
}

func alertFilterSeverity(severity string) alertdomain.AlertFilter {
	return alertdomain.AlertFilter{
		ActiveOnly: true,
		Severities: []alertdomain.AlertSeverity{alertdomain.AlertSeverity(severity)},
	}
}

func alertFilterOtherSeverities() alertdomain.AlertFilter {
	return alertdomain.AlertFilter{
		ActiveOnly: true,
		Severities: []alertdomain.AlertSeverity{
			alertdomain.AlertSeverity("p2"), alertdomain.AlertSeverity("p3"), alertdomain.AlertSeverity("info"),
		},
	}
}
