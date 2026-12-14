// Package application 实现 Dashboard 首页聚合查询。
package application

import (
	"context"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	execapp "github.com/734965549/aiops/internal/execution/application"
	execdomain "github.com/734965549/aiops/internal/execution/domain"
	rbdomain "github.com/734965549/aiops/internal/runbook/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

const defaultRecentExecutions = 10

// StatsReader 聚合 Dashboard 所需的跨模块统计读口。
type StatsReader interface {
	CountAlerts(ctx context.Context, filter alertdomain.AlertFilter) (int64, error)
	ListAlerts(ctx context.Context, filter alertdomain.AlertFilter) ([]alertdomain.Alert, error)
	CountTasks(ctx context.Context, filter execdomain.TaskFilter) (int64, error)
	ListTasks(ctx context.Context, filter execdomain.TaskFilter) ([]execdomain.Task, error)
	// 资产/变更计数与列表携带维度筛选（adr-global-context-switcher）；
	// dims 全空时语义与无筛选一致。incidents/runbooks 无维度锚点不带 dims（静态矩阵如实标注）。
	CountApplications(ctx context.Context, dims DimensionFilter) (int64, error)
	CountResources(ctx context.Context, dims DimensionFilter) (int64, error)
	CountRunbookTemplates(ctx context.Context, filter rbdomain.TemplateFilter) (int64, error)
	// 批次 W6：变更/事件健康评分输入（状态计数）。
	CountChangesByStatus(ctx context.Context, statuses []string) (int64, error)
	CountIncidentsByStatus(ctx context.Context, statuses []string) (int64, error)
	ListRecentChanges(ctx context.Context, limit int, dims DimensionFilter) ([]ChangeHint, error)
	ListRecentIncidents(ctx context.Context, limit int) ([]IncidentHint, error)
}

// ChangeHint 近期变更摘要（Dashboard 区块）。
type ChangeHint struct {
	ChangeID  string `json:"change_id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	RiskLevel string `json:"risk_level"`
}

// IncidentHint 近期事件摘要（Dashboard 区块）。
type IncidentHint struct {
	IncidentID string `json:"incident_id"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	Severity   string `json:"severity"`
}

// SummaryService 首页驾驶舱聚合服务。
type SummaryService struct {
	stats          StatsReader
	ownerTeamScope OwnerTeamScopeResolver
}

// NewSummaryService 构造聚合服务。
func NewSummaryService(stats StatsReader) *SummaryService {
	return &SummaryService{stats: stats}
}

// SetOwnerTeamScopeResolver 注入数据范围解析端口（批次 2）；未注入不过滤。
func (s *SummaryService) SetOwnerTeamScopeResolver(resolver OwnerTeamScopeResolver) {
	s.ownerTeamScope = resolver
}

// AlertMetrics 告警计数摘要。
type AlertMetrics struct {
	ActiveTotal int64 `json:"active_total"`
	P0          int64 `json:"p0"`
	P1          int64 `json:"p1"`
}

// ExecutionMetrics 执行任务摘要。
type ExecutionMetrics struct {
	PendingConfirm int64             `json:"pending_confirm"`
	Recent         []execapp.TaskDTO `json:"recent"`
}

// AssetMetrics 资产注册表摘要。
type AssetMetrics struct {
	Applications int64 `json:"applications"`
	Resources    int64 `json:"resources"`
}

// RunbookMetrics Runbook 摘要。
type RunbookMetrics struct {
	Total   int64 `json:"total"`
	Enabled int64 `json:"enabled"`
}

// ProcessingAlertHint 供前端拉取 Runbook 推荐的活跃告警提示。
type ProcessingAlertHint struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Severity string `json:"severity"`
	Status   string `json:"status"`
}

// SummaryDTO Dashboard 聚合响应。
type SummaryDTO struct {
	Alerts           AlertMetrics          `json:"alerts"`
	Executions       ExecutionMetrics      `json:"executions"`
	Assets           AssetMetrics          `json:"assets"`
	Runbooks         RunbookMetrics        `json:"runbooks"`
	ProcessingAlerts []ProcessingAlertHint `json:"processing_alerts"`
	// HealthScore 健康评分（批次 W6，确定性规则，口径见 ops/dashboard-contract.md）：
	// 100 起评，按活跃告警级别与开放事件级别扣分（各项有上限），下限 0。
	// 评分输入块降级时 score 为 -1（语义"不可评"，与真实低分可区分）。
	HealthScore     int            `json:"health_score"`
	ScoreDegraded   bool           `json:"score_degraded"`
	RecentChanges   []ChangeHint   `json:"recent_changes"`
	RecentIncidents []IncidentHint `json:"recent_incidents"`
	// Degraded 列出查询失败的区块名（alerts/executions/assets/runbooks/processing_alerts/changes/incidents）。
	// W4a：降级块计数为 0 但语义是"数据不可用"，与真实 0 必须可区分——
	// 前端依此渲染降级态而非数字。空数组表示全部块健康。
	Degraded []string `json:"degraded"`
}

// GetSummary 聚合首页指标；单块失败时返回 0/空列表，不阻断其它块。
// actorUserID 非空且已注入数据范围端口时，告警派生块按 owner_team 收窄（批次 2）。
func (s *SummaryService) GetSummary(ctx context.Context, actorUserID string, dims DimensionFilter) (*SummaryDTO, error) {
	if s == nil || s.stats == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "dashboard summary is not enabled")
	}
	scope, err := resolveOwnerTeamScope(ctx, s.ownerTeamScope, actorUserID)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "resolve data scope failed")
	}
	// 正交叠加：先数据范围（权限边界）后维度（视图收窄），两个装饰器均为纯合取注入次序无关。
	stats := dimensionStats(scopedStats(s.stats, scope), dims)
	out := &SummaryDTO{
		Executions:       ExecutionMetrics{Recent: []execapp.TaskDTO{}},
		ProcessingAlerts: []ProcessingAlertHint{},
		Degraded:         []string{},
	}
	degraded := map[string]bool{}
	markDegraded := func(block string) {
		if !degraded[block] {
			degraded[block] = true
			out.Degraded = append(out.Degraded, block)
		}
	}

	if active, err := stats.CountAlerts(ctx, alertdomain.AlertFilter{ActiveOnly: true}); err == nil {
		out.Alerts.ActiveTotal = active
	} else {
		markDegraded("alerts")
	}

	if p0, err := stats.CountAlerts(ctx, alertdomain.AlertFilter{
		ActiveOnly: true,
		Severities: []alertdomain.AlertSeverity{alertdomain.SeverityP0},
	}); err == nil {
		out.Alerts.P0 = p0
	} else {
		markDegraded("alerts")
	}

	if p1, err := stats.CountAlerts(ctx, alertdomain.AlertFilter{
		ActiveOnly: true,
		Severities: []alertdomain.AlertSeverity{alertdomain.SeverityP1},
	}); err == nil {
		out.Alerts.P1 = p1
	} else {
		markDegraded("alerts")
	}

	if pending, err := stats.CountTasks(ctx, execdomain.TaskFilter{
		Statuses: []execdomain.TaskStatus{execdomain.StatusPendingConfirm},
	}); err == nil {
		out.Executions.PendingConfirm = pending
	} else {
		markDegraded("executions")
	}

	if recentTasks, err := stats.ListTasks(ctx, execdomain.TaskFilter{
		Limit: defaultRecentExecutions,
	}); err == nil {
		recent := make([]execapp.TaskDTO, 0, len(recentTasks))
		for _, row := range recentTasks {
			recent = append(recent, execapp.ToTaskDTO(row))
		}
		out.Executions.Recent = recent
	} else {
		markDegraded("executions")
	}

	if appCount, err := stats.CountApplications(ctx, dims); err == nil {
		out.Assets.Applications = appCount
	} else {
		markDegraded("assets")
	}

	if resCount, err := stats.CountResources(ctx, dims); err == nil {
		out.Assets.Resources = resCount
	} else {
		markDegraded("assets")
	}

	if rbTotal, err := stats.CountRunbookTemplates(ctx, rbdomain.TemplateFilter{}); err == nil {
		out.Runbooks.Total = rbTotal
	} else {
		markDegraded("runbooks")
	}

	enabled := true
	if rbEnabled, err := stats.CountRunbookTemplates(ctx, rbdomain.TemplateFilter{Enabled: &enabled}); err == nil {
		out.Runbooks.Enabled = rbEnabled
	} else {
		markDegraded("runbooks")
	}

	if processing, err := stats.ListAlerts(ctx, alertdomain.AlertFilter{
		ActiveOnly: true,
		Statuses: []alertdomain.AlertStatus{
			alertdomain.StatusNew,
			alertdomain.StatusProcessing,
			alertdomain.StatusAcknowledged,
		},
		Limit: 5,
	}); err == nil {
		hints := make([]ProcessingAlertHint, 0, len(processing))
		for _, row := range processing {
			hints = append(hints, ProcessingAlertHint{
				ID: row.ID, Name: row.Name, Severity: string(row.Severity), Status: string(row.Status),
			})
		}
		out.ProcessingAlerts = hints
	} else {
		markDegraded("processing_alerts")
	}

	// ---- 批次 W6：健康评分 + 近期变更/事件区块 ----
	score, scoreDegraded := s.computeHealthScore(ctx, stats)
	out.HealthScore = score
	out.ScoreDegraded = scoreDegraded

	if changes, err := stats.ListRecentChanges(ctx, 5, dims); err == nil {
		out.RecentChanges = changes
	} else {
		out.RecentChanges = []ChangeHint{}
		markDegraded("changes")
	}

	if incidents, err := stats.ListRecentIncidents(ctx, 5); err == nil {
		out.RecentIncidents = incidents
	} else {
		out.RecentIncidents = []IncidentHint{}
		markDegraded("incidents")
	}

	return out, nil
}
