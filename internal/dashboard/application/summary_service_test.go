package application

import (
	"context"
	"errors"
	"testing"
	"time"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	execdomain "github.com/734965549/aiops/internal/execution/domain"
	rbdomain "github.com/734965549/aiops/internal/runbook/domain"
)

type fakeDashboardStats struct {
	alertCounts     map[string]int64
	incidentOpen    int64
	incidentErr     error
	alertErr        error
	recentChanges   []ChangeHint
	recentIncidents []IncidentHint
	tasks           []execdomain.Task
	pending         int64
	apps            int64
	resources       int64
	rbTotal         int64
	rbEnabled       int64
	alerts          []alertdomain.Alert
}

func (f *fakeDashboardStats) CountAlerts(_ context.Context, filter alertdomain.AlertFilter) (int64, error) {
	if f.alertErr != nil {
		return 0, f.alertErr
	}
	if len(filter.Severities) > 0 {
		var total int64
		for _, sev := range filter.Severities {
			total += f.alertCounts[string(sev)]
		}
		return total, nil
	}
	if filter.ActiveOnly {
		return f.alertCounts["active"], nil
	}
	return 0, nil
}

func (f *fakeDashboardStats) ListAlerts(_ context.Context, _ alertdomain.AlertFilter) ([]alertdomain.Alert, error) {
	return f.alerts, nil
}

func (f *fakeDashboardStats) CountTasks(_ context.Context, filter execdomain.TaskFilter) (int64, error) {
	if len(filter.Statuses) == 1 && filter.Statuses[0] == execdomain.StatusPendingConfirm {
		return f.pending, nil
	}
	return 0, nil
}

func (f *fakeDashboardStats) ListTasks(_ context.Context, _ execdomain.TaskFilter) ([]execdomain.Task, error) {
	return f.tasks, nil
}

func (f *fakeDashboardStats) CountApplications(context.Context, DimensionFilter) (int64, error) {
	return f.apps, nil
}

func (f *fakeDashboardStats) CountResources(context.Context, DimensionFilter) (int64, error) {
	return f.resources, nil
}

func (f *fakeDashboardStats) CountRunbookTemplates(_ context.Context, filter rbdomain.TemplateFilter) (int64, error) {
	if filter.Enabled != nil && *filter.Enabled {
		return f.rbEnabled, nil
	}
	return f.rbTotal, nil
}

func TestSummaryService_GetSummary(t *testing.T) {
	now := time.Now().UTC()
	stats := &fakeDashboardStats{
		alertCounts: map[string]int64{"active": 12, "p0": 2, "p1": 4},
		pending:     3,
		apps:        5,
		resources:   18,
		rbTotal:     8,
		rbEnabled:   6,
		tasks: []execdomain.Task{
			{ID: "t1", Name: "Restart pod", Status: execdomain.StatusSuccess, CreatedAt: now},
		},
		alerts: []alertdomain.Alert{
			{ID: "a1", Name: "HighCPU", Severity: alertdomain.SeverityP1, Status: alertdomain.StatusProcessing},
		},
	}
	svc := NewSummaryService(stats)
	out, err := svc.GetSummary(context.Background(), "", DimensionFilter{})
	if err != nil {
		t.Fatalf("get summary: %v", err)
	}
	if out.Alerts.ActiveTotal != 12 || out.Alerts.P0 != 2 || out.Alerts.P1 != 4 {
		t.Fatalf("unexpected alerts: %+v", out.Alerts)
	}
	if out.Executions.PendingConfirm != 3 || len(out.Executions.Recent) != 1 {
		t.Fatalf("unexpected executions: %+v", out.Executions)
	}
	if out.Assets.Applications != 5 || out.Assets.Resources != 18 {
		t.Fatalf("unexpected assets: %+v", out.Assets)
	}
	if out.Runbooks.Total != 8 || out.Runbooks.Enabled != 6 {
		t.Fatalf("unexpected runbooks: %+v", out.Runbooks)
	}
	if len(out.ProcessingAlerts) != 1 || out.ProcessingAlerts[0].ID != "a1" {
		t.Fatalf("unexpected processing alerts: %+v", out.ProcessingAlerts)
	}
}

type partialFailDashboardStats struct {
	fakeDashboardStats
	failAlerts bool
}

func (f *partialFailDashboardStats) CountAlerts(context.Context, alertdomain.AlertFilter) (int64, error) {
	if f.failAlerts {
		return 0, errors.New("alerts unavailable")
	}
	return f.fakeDashboardStats.CountAlerts(context.Background(), alertdomain.AlertFilter{ActiveOnly: true})
}

func TestSummaryService_GetSummaryPartialFailure(t *testing.T) {
	stats := &partialFailDashboardStats{
		fakeDashboardStats: fakeDashboardStats{
			alertCounts: map[string]int64{"active": 12},
			apps:        5,
		},
		failAlerts: true,
	}
	svc := NewSummaryService(stats)
	out, err := svc.GetSummary(context.Background(), "", DimensionFilter{})
	if err != nil {
		t.Fatalf("get summary: %v", err)
	}
	if out.Alerts.ActiveTotal != 0 {
		t.Fatalf("expected zero alerts on failure, got %d", out.Alerts.ActiveTotal)
	}
	if out.Assets.Applications != 5 {
		t.Fatalf("expected assets block to succeed, got %d", out.Assets.Applications)
	}
}

// ---- 批次 W6 健康评分输入实现 ----

func (f *fakeDashboardStats) CountChangesByStatus(context.Context, []string) (int64, error) {
	return 0, nil
}

func (f *fakeDashboardStats) CountIncidentsByStatus(_ context.Context, statuses []string) (int64, error) {
	if f.incidentErr != nil {
		return 0, f.incidentErr
	}
	if len(statuses) > 0 {
		return f.incidentOpen, nil
	}
	return 0, nil
}

func (f *fakeDashboardStats) ListRecentChanges(context.Context, int, DimensionFilter) ([]ChangeHint, error) {
	return f.recentChanges, nil
}

func (f *fakeDashboardStats) ListRecentIncidents(context.Context, int) ([]IncidentHint, error) {
	return f.recentIncidents, nil
}

func TestHealthScorePerfect(t *testing.T) {
	svc := NewSummaryService(&fakeDashboardStats{alertCounts: map[string]int64{}})
	out, err := svc.GetSummary(context.Background(), "", DimensionFilter{})
	if err != nil {
		t.Fatalf("summary failed: %v", err)
	}
	if out.HealthScore != 100 || out.ScoreDegraded {
		t.Fatalf("clean state must score 100, got %d degraded=%v", out.HealthScore, out.ScoreDegraded)
	}
}

func TestHealthScorePenalties(t *testing.T) {
	// 2×P0(-30) + 1×P1(-8) + 3×其它(-6) + 1×开放事件(-10) = 46 分。
	svc := NewSummaryService(&fakeDashboardStats{
		alertCounts:  map[string]int64{"p0": 2, "p1": 1, "p2": 3},
		incidentOpen: 1,
	})
	out, err := svc.GetSummary(context.Background(), "", DimensionFilter{})
	if err != nil {
		t.Fatalf("summary failed: %v", err)
	}
	if out.HealthScore != 46 {
		t.Fatalf("want 46 got %d", out.HealthScore)
	}
}

func TestHealthScoreCaps(t *testing.T) {
	// P0 扣分封顶 45：10×15=150 -> 45；P1 封顶 24；其它封顶 10；事件封顶 20。
	svc := NewSummaryService(&fakeDashboardStats{
		alertCounts:  map[string]int64{"p0": 10, "p1": 10, "p2": 20},
		incidentOpen: 5,
	})
	out, _ := svc.GetSummary(context.Background(), "", DimensionFilter{})
	want := 100 - 45 - 24 - 10 - 20
	if out.HealthScore != want {
		t.Fatalf("caps wrong: want %d got %d", want, out.HealthScore)
	}
}

func TestHealthScoreFloor(t *testing.T) {
	// 扣分超 100 时下限 0——单靠 cap 合计 99 不到 0，验证下限语义不负数。
	svc := NewSummaryService(&fakeDashboardStats{
		alertCounts:  map[string]int64{"p0": 100, "p1": 100, "p2": 100},
		incidentOpen: 100,
	})
	out, _ := svc.GetSummary(context.Background(), "", DimensionFilter{})
	if out.HealthScore < 0 {
		t.Fatalf("score must floor at 0, got %d", out.HealthScore)
	}
}

func TestHealthScoreDegraded(t *testing.T) {
	svc := NewSummaryService(&fakeDashboardStats{
		alertCounts: map[string]int64{},
		alertErr:    errors.New("db down"),
	})
	out, _ := svc.GetSummary(context.Background(), "", DimensionFilter{})
	if out.HealthScore != -1 || !out.ScoreDegraded {
		t.Fatalf("degraded input must score -1, got %d degraded=%v", out.HealthScore, out.ScoreDegraded)
	}
}

func TestRecentBlocksPopulated(t *testing.T) {
	svc := NewSummaryService(&fakeDashboardStats{
		alertCounts: map[string]int64{},
		recentChanges: []ChangeHint{
			{ChangeID: "chg-1", Title: "发布 v2", Status: "releasing", RiskLevel: "high"},
		},
		recentIncidents: []IncidentHint{
			{IncidentID: "inc-1", Title: "网关超时", Status: "mitigating", Severity: "p1"},
		},
	})
	out, _ := svc.GetSummary(context.Background(), "", DimensionFilter{})
	if len(out.RecentChanges) != 1 || out.RecentChanges[0].ChangeID != "chg-1" {
		t.Fatalf("recent changes wrong: %+v", out.RecentChanges)
	}
	if len(out.RecentIncidents) != 1 || out.RecentIncidents[0].IncidentID != "inc-1" {
		t.Fatalf("recent incidents wrong: %+v", out.RecentIncidents)
	}
}
