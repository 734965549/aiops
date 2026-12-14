package application

import (
	"context"
	"errors"
	"testing"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	execdomain "github.com/734965549/aiops/internal/execution/domain"
	rbdomain "github.com/734965549/aiops/internal/runbook/domain"
)

// errDashboardStats 按块注入错误的 StatsReader——验证降级可区分语义（W4a）。
type errDashboardStats struct {
	alertErr   bool
	taskErr    bool
	assetErr   bool
	runbookErr bool
}

var errInjected = errors.New("stats backend down")

func (f *errDashboardStats) CountAlerts(context.Context, alertdomain.AlertFilter) (int64, error) {
	if f.alertErr {
		return 0, errInjected
	}
	return 0, nil
}

func (f *errDashboardStats) ListAlerts(context.Context, alertdomain.AlertFilter) ([]alertdomain.Alert, error) {
	if f.alertErr {
		return nil, errInjected
	}
	return nil, nil
}

func (f *errDashboardStats) CountTasks(context.Context, execdomain.TaskFilter) (int64, error) {
	if f.taskErr {
		return 0, errInjected
	}
	return 0, nil
}

func (f *errDashboardStats) ListTasks(context.Context, execdomain.TaskFilter) ([]execdomain.Task, error) {
	if f.taskErr {
		return nil, errInjected
	}
	return []execdomain.Task{}, nil
}

func (f *errDashboardStats) CountApplications(context.Context, DimensionFilter) (int64, error) {
	if f.assetErr {
		return 0, errInjected
	}
	return 3, nil
}

func (f *errDashboardStats) CountResources(context.Context, DimensionFilter) (int64, error) {
	if f.assetErr {
		return 0, errInjected
	}
	return 7, nil
}

func (f *errDashboardStats) CountRunbookTemplates(context.Context, rbdomain.TemplateFilter) (int64, error) {
	if f.runbookErr {
		return 0, errInjected
	}
	return 0, nil
}

func containsBlock(list []string, block string) bool {
	for _, item := range list {
		if item == block {
			return true
		}
	}
	return false
}

func TestSummaryHealthyAllBlocksNoDegraded(t *testing.T) {
	svc := NewSummaryService(&errDashboardStats{})
	out, err := svc.GetSummary(context.Background(), "", DimensionFilter{})
	if err != nil {
		t.Fatalf("get summary: %v", err)
	}
	if len(out.Degraded) != 0 {
		t.Fatalf("healthy backend must have empty degraded, got %+v", out.Degraded)
	}
	if out.Assets.Applications != 3 || out.Assets.Resources != 7 {
		t.Fatalf("real counts must pass through: %+v", out.Assets)
	}
}

func TestSummaryDegradedBlocksDistinguishable(t *testing.T) {
	svc := NewSummaryService(&errDashboardStats{alertErr: true, assetErr: true})
	out, err := svc.GetSummary(context.Background(), "", DimensionFilter{})
	if err != nil {
		t.Fatalf("degraded blocks must not fail whole summary: %v", err)
	}
	// 降级块：alerts 三次计数+列表全败但只登记一次；assets 同理。
	if !containsBlock(out.Degraded, "alerts") || !containsBlock(out.Degraded, "assets") {
		t.Fatalf("alerts/assets must be marked degraded: %+v", out.Degraded)
	}
	if containsBlock(out.Degraded, "executions") || containsBlock(out.Degraded, "runbooks") {
		t.Fatalf("healthy blocks must not be degraded: %+v", out.Degraded)
	}
	// 降级块计数归零但不可误读为真实 0——degraded 数组是区分依据。
	if out.Alerts.ActiveTotal != 0 || out.Assets.Applications != 0 {
		t.Fatalf("degraded counts expected 0: %+v", out)
	}
	// 块内去重：alerts 多次失败只出现一次。
	count := 0
	for _, b := range out.Degraded {
		if b == "alerts" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("alerts must appear exactly once in degraded: %+v", out.Degraded)
	}
}

// ---- 批次 W6 接口扩展方法 ----

func (e *errDashboardStats) CountChangesByStatus(context.Context, []string) (int64, error) {
	return 0, nil
}

func (e *errDashboardStats) CountIncidentsByStatus(context.Context, []string) (int64, error) {
	return 0, nil
}

func (e *errDashboardStats) ListRecentChanges(context.Context, int, DimensionFilter) ([]ChangeHint, error) {
	return nil, nil
}

func (e *errDashboardStats) ListRecentIncidents(context.Context, int) ([]IncidentHint, error) {
	return nil, nil
}
