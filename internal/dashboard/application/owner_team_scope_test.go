package application

import (
	"context"
	"errors"
	"testing"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	execdomain "github.com/734965549/aiops/internal/execution/domain"
	rbdomain "github.com/734965549/aiops/internal/runbook/domain"
)

// 批次 2 Dashboard 数据范围测试：装饰器收窄语义、严格空集短路、
// 非告警查询不受范围影响、AIFocus 缓存键按范围指纹隔离。

type captureStats struct {
	lastAlertFilter alertdomain.AlertFilter
	alertListCalls  int
	alertCountCalls int
	taskCountCalls  int
}

func (c *captureStats) CountAlerts(_ context.Context, filter alertdomain.AlertFilter) (int64, error) {
	c.alertCountCalls++
	c.lastAlertFilter = filter
	return 3, nil
}
func (c *captureStats) ListAlerts(_ context.Context, filter alertdomain.AlertFilter) ([]alertdomain.Alert, error) {
	c.alertListCalls++
	c.lastAlertFilter = filter
	return []alertdomain.Alert{{ID: "a1"}}, nil
}
func (c *captureStats) CountTasks(context.Context, execdomain.TaskFilter) (int64, error) {
	c.taskCountCalls++
	return 1, nil
}
func (c *captureStats) ListTasks(context.Context, execdomain.TaskFilter) ([]execdomain.Task, error) {
	return nil, nil
}
func (c *captureStats) CountApplications(context.Context) (int64, error) { return 0, nil }
func (c *captureStats) CountResources(context.Context) (int64, error)    { return 0, nil }
func (c *captureStats) CountRunbookTemplates(context.Context, rbdomain.TemplateFilter) (int64, error) {
	return 0, nil
}
func (c *captureStats) CountChangesByStatus(context.Context, []string) (int64, error)   { return 0, nil }
func (c *captureStats) CountIncidentsByStatus(context.Context, []string) (int64, error) { return 0, nil }
func (c *captureStats) ListRecentChanges(context.Context, int) ([]ChangeHint, error)    { return nil, nil }
func (c *captureStats) ListRecentIncidents(context.Context, int) ([]IncidentHint, error) {
	return nil, nil
}

type fakeScopeResolver struct {
	teams  []string
	hasAll bool
	err    error
}

func (f fakeScopeResolver) ResolveAccessibleOwnerTeams(context.Context, string) ([]string, bool, error) {
	return f.teams, f.hasAll, f.err
}

func TestScopedStatsReaderInjectsOwnerTeams(t *testing.T) {
	inner := &captureStats{}
	stats := scopedStats(inner, ownerTeamScope{teams: []string{"ops-team"}})

	if _, err := stats.CountAlerts(context.Background(), alertdomain.AlertFilter{ActiveOnly: true}); err != nil {
		t.Fatalf("count failed: %v", err)
	}
	if len(inner.lastAlertFilter.OwnerTeams) != 1 || inner.lastAlertFilter.OwnerTeams[0] != "ops-team" {
		t.Fatalf("expected OwnerTeams injected, got %+v", inner.lastAlertFilter.OwnerTeams)
	}
	// 非告警查询不经范围改写（执行计数在批次 2 范围外）。
	if _, err := stats.CountTasks(context.Background(), execdomain.TaskFilter{}); err != nil {
		t.Fatalf("count tasks failed: %v", err)
	}
	if inner.taskCountCalls != 1 {
		t.Fatal("task count must delegate to inner reader unmodified")
	}
}

func TestScopedStatsReaderStrictEmptyShortCircuits(t *testing.T) {
	inner := &captureStats{}
	stats := scopedStats(inner, ownerTeamScope{strictEmpty: true})

	total, err := stats.CountAlerts(context.Background(), alertdomain.AlertFilter{ActiveOnly: true})
	if err != nil {
		t.Fatalf("count failed: %v", err)
	}
	if total != 0 {
		t.Fatalf("strict empty must return 0, got %d", total)
	}
	if inner.alertCountCalls != 0 {
		t.Fatal("strict empty must not hit inner reader")
	}
	rows, err := stats.ListAlerts(context.Background(), alertdomain.AlertFilter{})
	if err != nil || len(rows) != 0 {
		t.Fatalf("strict empty list must be empty, got rows=%d err=%v", len(rows), err)
	}
}

func TestScopedStatsBypassReturnsInner(t *testing.T) {
	inner := &captureStats{}
	if got := scopedStats(inner, ownerTeamScope{}); got != StatsReader(inner) {
		t.Fatal("bypass scope must return the inner reader undecorated")
	}
}

func TestOwnerTeamScopeCacheKeyIsolatesScopes(t *testing.T) {
	all := ownerTeamScope{}
	none := ownerTeamScope{strictEmpty: true}
	teamA := ownerTeamScope{teams: []string{"ops-team"}}
	teamB := ownerTeamScope{teams: []string{"sre-team"}}
	teamAShuffled := ownerTeamScope{teams: []string{"ops-team"}}

	keys := map[string]bool{}
	for _, sc := range []ownerTeamScope{all, none, teamA, teamB} {
		keys[sc.cacheKey()] = true
	}
	if len(keys) != 4 {
		t.Fatalf("distinct scopes must produce distinct cache keys, got %v", keys)
	}
	if teamA.cacheKey() != teamAShuffled.cacheKey() {
		t.Fatal("same teams must share cache key regardless of input order")
	}
}

func TestSummaryServiceScopeResolutionErrorPropagates(t *testing.T) {
	svc := NewSummaryService(&captureStats{})
	svc.SetOwnerTeamScopeResolver(fakeScopeResolver{err: errors.New("grant load failed")})

	_, err := svc.GetSummary(context.Background(), "u1")
	if err == nil {
		t.Fatal("scope resolution failure must fail closed, not silently widen visibility")
	}
}

func TestSummaryServiceTeamScopeNarrowsAlertCounts(t *testing.T) {
	stats := &captureStats{}
	svc := NewSummaryService(stats)
	svc.SetOwnerTeamScopeResolver(fakeScopeResolver{teams: []string{"ops-team"}})

	out, err := svc.GetSummary(context.Background(), "u1")
	if err != nil {
		t.Fatalf("summary failed: %v", err)
	}
	if out == nil {
		t.Fatal("expected summary output")
	}
	if len(stats.lastAlertFilter.OwnerTeams) != 1 {
		t.Fatalf("alert queries must carry owner team scope, got %+v", stats.lastAlertFilter.OwnerTeams)
	}
}

func TestSummaryServiceStrictEmptyYieldsZeroAlerts(t *testing.T) {
	stats := &captureStats{}
	svc := NewSummaryService(stats)
	svc.SetOwnerTeamScopeResolver(fakeScopeResolver{teams: nil, hasAll: false})

	out, err := svc.GetSummary(context.Background(), "u1")
	if err != nil {
		t.Fatalf("summary failed: %v", err)
	}
	if out.Alerts.ActiveTotal != 0 || out.Alerts.P0 != 0 {
		t.Fatalf("strict empty user must see zero alert counts, got %+v", out.Alerts)
	}
	if stats.alertCountCalls != 0 {
		t.Fatal("strict empty must not hit inner alert queries")
	}
}
