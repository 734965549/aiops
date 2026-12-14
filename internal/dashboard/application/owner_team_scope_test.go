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
	lastTaskFilter  execdomain.TaskFilter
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
func (c *captureStats) CountTasks(_ context.Context, filter execdomain.TaskFilter) (int64, error) {
	c.taskCountCalls++
	c.lastTaskFilter = filter
	return 1, nil
}
func (c *captureStats) ListTasks(_ context.Context, filter execdomain.TaskFilter) ([]execdomain.Task, error) {
	c.lastTaskFilter = filter
	return nil, nil
}
func (c *captureStats) CountApplications(context.Context, DimensionFilter) (int64, error) {
	return 0, nil
}
func (c *captureStats) CountResources(context.Context, DimensionFilter) (int64, error) {
	return 0, nil
}
func (c *captureStats) CountRunbookTemplates(context.Context, rbdomain.TemplateFilter) (int64, error) {
	return 0, nil
}
func (c *captureStats) CountChangesByStatus(context.Context, []string) (int64, error)   { return 0, nil }
func (c *captureStats) CountIncidentsByStatus(context.Context, []string) (int64, error) { return 0, nil }
func (c *captureStats) ListRecentChanges(context.Context, int, DimensionFilter) ([]ChangeHint, error) {
	return nil, nil
}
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
	// 无 userID 的合成 scope（非生产状态）：执行计数委派不改写——
	// 生产链中 teams 非空恒伴随 userID（创建者腿必需）。
	if _, err := stats.CountTasks(context.Background(), execdomain.TaskFilter{}); err != nil {
		t.Fatalf("count tasks failed: %v", err)
	}
	if inner.taskCountCalls != 1 {
		t.Fatal("task count must delegate to inner reader unmodified")
	}
}

// 批次 Z4b 执行计数收窄测试：创建者腿+告警派生腿注入、strictEmpty 只剩创建者腿、
// 变更/事件计数不过滤（协作对象设计决策）、缓存键用户级隔离。

func TestScopedStatsReaderNarrowsTaskCounts(t *testing.T) {
	inner := &captureStats{}
	stats := scopedStats(inner, ownerTeamScope{teams: []string{"ops-team"}, userID: "u1"})

	if _, err := stats.CountTasks(context.Background(), execdomain.TaskFilter{}); err != nil {
		t.Fatalf("count tasks: %v", err)
	}
	if inner.lastTaskFilter.ScopeCreator != "u1" {
		t.Fatalf("creator leg missing: %+v", inner.lastTaskFilter)
	}
	if len(inner.lastTaskFilter.ScopeOwnerTeams) != 1 || inner.lastTaskFilter.ScopeOwnerTeams[0] != "ops-team" {
		t.Fatalf("teams leg missing: %+v", inner.lastTaskFilter.ScopeOwnerTeams)
	}
	if _, err := stats.ListTasks(context.Background(), execdomain.TaskFilter{Limit: 5}); err != nil {
		t.Fatalf("list tasks: %v", err)
	}
	if inner.lastTaskFilter.ScopeCreator != "u1" {
		t.Fatalf("recent list must be scoped too: %+v", inner.lastTaskFilter)
	}
}

func TestScopedStatsReaderStrictEmptyKeepsCreatorLeg(t *testing.T) {
	inner := &captureStats{}
	stats := scopedStats(inner, ownerTeamScope{strictEmpty: true, userID: "u1"})
	if _, err := stats.CountTasks(context.Background(), execdomain.TaskFilter{}); err != nil {
		t.Fatalf("count tasks: %v", err)
	}
	if inner.lastTaskFilter.ScopeCreator != "u1" {
		t.Fatalf("creator leg must survive strict-empty: %+v", inner.lastTaskFilter)
	}
	if len(inner.lastTaskFilter.ScopeOwnerTeams) != 0 {
		t.Fatalf("teams leg must be empty: %+v", inner.lastTaskFilter.ScopeOwnerTeams)
	}
	// 告警在 strictEmpty 下仍是严格空集（两语义差异是有意的：创建者腿是归属事实）。
	if _, err := stats.CountAlerts(context.Background(), alertdomain.AlertFilter{}); err != nil {
		t.Fatalf("count alerts: %v", err)
	}
	if inner.alertCountCalls != 0 {
		t.Fatal("strict-empty alerts must short-circuit")
	}
}

func TestScopedStatsCacheKeyUserIsolated(t *testing.T) {
	// 同 team 不同用户：创建者腿使可见集不同，缓存键必须不同（防泄露）。
	key1 := (ownerTeamScope{teams: []string{"ops"}, userID: "u1"}).cacheKey()
	key2 := (ownerTeamScope{teams: []string{"ops"}, userID: "u2"}).cacheKey()
	if key1 == key2 {
		t.Fatalf("same-team different-user cache keys must differ: %q", key1)
	}
	if (ownerTeamScope{}).cacheKey() != "all" {
		t.Fatal("bypass scope must keep shared all key")
	}
	// 同用户同 team：键稳定（缓存复用正确性）。
	if key1 != (ownerTeamScope{teams: []string{"ops"}, userID: "u1"}).cacheKey() {
		t.Fatal("same user+teams must produce stable key")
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

	_, err := svc.GetSummary(context.Background(), "u1", DimensionFilter{})
	if err == nil {
		t.Fatal("scope resolution failure must fail closed, not silently widen visibility")
	}
}

func TestSummaryServiceTeamScopeNarrowsAlertCounts(t *testing.T) {
	stats := &captureStats{}
	svc := NewSummaryService(stats)
	svc.SetOwnerTeamScopeResolver(fakeScopeResolver{teams: []string{"ops-team"}})

	out, err := svc.GetSummary(context.Background(), "u1", DimensionFilter{})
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

	out, err := svc.GetSummary(context.Background(), "u1", DimensionFilter{})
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
