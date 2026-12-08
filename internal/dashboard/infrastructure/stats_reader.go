package infrastructure

import (
	"context"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	changeapp "github.com/734965549/aiops/internal/change/application"
	changedomain "github.com/734965549/aiops/internal/change/domain"
	dashapp "github.com/734965549/aiops/internal/dashboard/application"
	execdomain "github.com/734965549/aiops/internal/execution/domain"
	incidentdomain "github.com/734965549/aiops/internal/incident/domain"
	rbdomain "github.com/734965549/aiops/internal/runbook/domain"
)

// RepoStatsReader 基于各模块仓储实现 Dashboard 统计读口。
type RepoStatsReader struct {
	Alerts    alertdomain.AlertRepository
	Tasks     execdomain.TaskRepository
	Apps      assetdomain.ApplicationRepository
	Resources assetdomain.ResourceRepository
	Templates rbdomain.TemplateRepository
	Changes   changeRepoReader
	Incidents incidentRepoReader
}

// changeRepoReader 变更统计/列表最小读口（与 change application.Repository 子集对齐）。
type changeRepoReader interface {
	Count(ctx context.Context, filter changeapp.Filter) (int64, error)
	List(ctx context.Context, filter changeapp.Filter) ([]changedomain.Change, error)
}

// incidentRepoReader 事件统计/列表最小读口。
type incidentRepoReader interface {
	Count(ctx context.Context, filter incidentdomain.Filter) (int64, error)
	List(ctx context.Context, filter incidentdomain.Filter) ([]incidentdomain.Incident, error)
}

var _ dashapp.StatsReader = (*RepoStatsReader)(nil)

func (r *RepoStatsReader) CountAlerts(ctx context.Context, filter alertdomain.AlertFilter) (int64, error) {
	if r == nil || r.Alerts == nil {
		return 0, nil
	}
	return r.Alerts.Count(ctx, filter)
}

func (r *RepoStatsReader) ListAlerts(ctx context.Context, filter alertdomain.AlertFilter) ([]alertdomain.Alert, error) {
	if r == nil || r.Alerts == nil {
		return nil, nil
	}
	return r.Alerts.List(ctx, filter)
}

func (r *RepoStatsReader) CountTasks(ctx context.Context, filter execdomain.TaskFilter) (int64, error) {
	if r == nil || r.Tasks == nil {
		return 0, nil
	}
	return r.Tasks.Count(ctx, filter)
}

func (r *RepoStatsReader) ListTasks(ctx context.Context, filter execdomain.TaskFilter) ([]execdomain.Task, error) {
	if r == nil || r.Tasks == nil {
		return nil, nil
	}
	return r.Tasks.List(ctx, filter)
}

func (r *RepoStatsReader) CountApplications(ctx context.Context) (int64, error) {
	if r == nil || r.Apps == nil {
		return 0, nil
	}
	return r.Apps.Count(ctx)
}

func (r *RepoStatsReader) CountResources(ctx context.Context) (int64, error) {
	if r == nil || r.Resources == nil {
		return 0, nil
	}
	return r.Resources.Count(ctx)
}

func (r *RepoStatsReader) CountRunbookTemplates(ctx context.Context, filter rbdomain.TemplateFilter) (int64, error) {
	if r == nil || r.Templates == nil {
		return 0, nil
	}
	return r.Templates.Count(ctx, filter)
}

// CountChangesByStatus 按状态集合计数变更（批次 W6 健康评分输入）。
func (r *RepoStatsReader) CountChangesByStatus(ctx context.Context, statuses []string) (int64, error) {
	if r == nil || r.Changes == nil {
		return 0, nil
	}
	var total int64
	for _, status := range statuses {
		n, err := r.Changes.Count(ctx, changeapp.Filter{Status: status})
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// CountIncidentsByStatus 按状态集合计数事件（批次 W6 健康评分输入）。
func (r *RepoStatsReader) CountIncidentsByStatus(ctx context.Context, statuses []string) (int64, error) {
	if r == nil || r.Incidents == nil {
		return 0, nil
	}
	var total int64
	for _, status := range statuses {
		n, err := r.Incidents.Count(ctx, incidentdomain.Filter{Status: status})
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// ListRecentChanges 近期变更摘要（按创建倒序上限 limit）。
func (r *RepoStatsReader) ListRecentChanges(ctx context.Context, limit int) ([]dashapp.ChangeHint, error) {
	if r == nil || r.Changes == nil {
		return nil, nil
	}
	items, err := r.Changes.List(ctx, changeapp.Filter{Limit: limit})
	if err != nil {
		return nil, err
	}
	out := make([]dashapp.ChangeHint, 0, len(items))
	for i := range items {
		out = append(out, dashapp.ChangeHint{
			ChangeID: items[i].ChangeID, Title: items[i].Title,
			Status: string(items[i].Status), RiskLevel: items[i].RiskLevel,
		})
	}
	return out, nil
}

// ListRecentIncidents 近期事件摘要。
func (r *RepoStatsReader) ListRecentIncidents(ctx context.Context, limit int) ([]dashapp.IncidentHint, error) {
	if r == nil || r.Incidents == nil {
		return nil, nil
	}
	items, err := r.Incidents.List(ctx, incidentdomain.Filter{Page: 1, PageSize: limit})
	if err != nil {
		return nil, err
	}
	out := make([]dashapp.IncidentHint, 0, len(items))
	for i := range items {
		out = append(out, dashapp.IncidentHint{
			IncidentID: items[i].IncidentID, Title: items[i].Title,
			Status: string(items[i].Status), Severity: string(items[i].Severity),
		})
	}
	return out, nil
}
