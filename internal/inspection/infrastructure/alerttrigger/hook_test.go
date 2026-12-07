package alerttrigger

import (
	"context"
	"sync"
	"testing"
	"time"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	"github.com/734965549/aiops/internal/inspection/application"
	"github.com/734965549/aiops/internal/inspection/domain"
)

type memPolicyRepo struct {
	items []domain.InspectionPolicy
}

func (r *memPolicyRepo) Create(context.Context, *domain.InspectionPolicy) error { return nil }
func (r *memPolicyRepo) Update(context.Context, *domain.InspectionPolicy) error { return nil }
func (r *memPolicyRepo) GetByID(context.Context, string) (*domain.InspectionPolicy, error) {
	return nil, domain.ErrNotFound
}
func (r *memPolicyRepo) List(_ context.Context, filter domain.PolicyFilter) ([]domain.InspectionPolicy, error) {
	out := []domain.InspectionPolicy{}
	for _, p := range r.items {
		if filter.Enabled != nil && p.Enabled != *filter.Enabled {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}
func (r *memPolicyRepo) Count(context.Context, domain.PolicyFilter) (int64, error) { return 0, nil }
func (r *memPolicyRepo) SoftDelete(context.Context, string) error                  { return nil }

type fakeRunner struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeRunner) TriggerRun(_ context.Context, _ application.Actor, policyID string, trigger domain.TriggerType) (*application.RunDTO, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if trigger != domain.TriggerAlert {
		return nil, domain.ErrInvalidArgument
	}
	f.calls = append(f.calls, policyID)
	return &application.RunDTO{}, nil
}

func (f *fakeRunner) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func testAlert() *alertdomain.Alert {
	return &alertdomain.Alert{
		ID: "al-1", Name: "cpu high", ResourceType: "ecs", ApplicationID: "app-1",
		Labels: map[string]string{"account_id": "acc-1"},
	}
}

func enabledPolicy(id string, scope domain.PolicyScope) domain.InspectionPolicy {
	return domain.InspectionPolicy{PolicyID: id, Name: id, Enabled: true, Scope: scope, Checks: []string{"metrics.cpu"}}
}

func TestHookMatchesThreeDimensions(t *testing.T) {
	repo := &memPolicyRepo{items: []domain.InspectionPolicy{
		enabledPolicy("pol-hit", domain.PolicyScope{AccountID: "acc-1", ResourceTypes: []string{"ecs"}, ApplicationIDs: []string{"app-1"}}),
		enabledPolicy("pol-wrong-account", domain.PolicyScope{AccountID: "acc-2"}),
		enabledPolicy("pol-wrong-rtype", domain.PolicyScope{AccountID: "acc-1", ResourceTypes: []string{"rds"}}),
		enabledPolicy("pol-wrong-app", domain.PolicyScope{AccountID: "acc-1", ApplicationIDs: []string{"app-2"}}),
		enabledPolicy("pol-open", domain.PolicyScope{AccountID: "acc-1"}), // 空资源类型/应用=不限
	}}
	runner := &fakeRunner{}
	hook := NewHookWithRunner(repo, runner)

	hook.OnAlertFiring(context.Background(), testAlert())
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && runner.count() < 2 {
		time.Sleep(5 * time.Millisecond)
	}
	if runner.count() != 2 {
		t.Fatalf("triggered = %d, want 2 (pol-hit + pol-open): %+v", runner.count(), runner.calls)
	}
}

func TestHookDedupSameAlertPolicy(t *testing.T) {
	repo := &memPolicyRepo{items: []domain.InspectionPolicy{
		enabledPolicy("pol-hit", domain.PolicyScope{AccountID: "acc-1"}),
	}}
	runner := &fakeRunner{}
	hook := NewHookWithRunner(repo, runner)

	hook.OnAlertFiring(context.Background(), testAlert())
	hook.OnAlertFiring(context.Background(), testAlert()) // 重复 firing webhook
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && runner.count() < 1 {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond) // 给第二次（应被去重）留出暴露窗口
	if runner.count() != 1 {
		t.Fatalf("dedup broken: triggered = %d, want 1", runner.count())
	}
	// 不同告警同策略不受去重影响。
	other := testAlert()
	other.ID = "al-2"
	hook.OnAlertFiring(context.Background(), other)
	for time.Now().Before(deadline) && runner.count() < 2 {
		time.Sleep(5 * time.Millisecond)
	}
	if runner.count() != 2 {
		t.Fatalf("distinct alert must trigger: count = %d", runner.count())
	}
}

func TestHookDisabledPolicySkipped(t *testing.T) {
	disabled := enabledPolicy("pol-off", domain.PolicyScope{AccountID: "acc-1"})
	disabled.Enabled = false
	repo := &memPolicyRepo{items: []domain.InspectionPolicy{disabled}}
	runner := &fakeRunner{}
	hook := NewHookWithRunner(repo, runner)
	hook.OnAlertFiring(context.Background(), testAlert())
	time.Sleep(30 * time.Millisecond)
	if runner.count() != 0 {
		t.Fatalf("disabled policy must not trigger: %d", runner.count())
	}
}

func TestHookMissingAccountLabelNoMatch(t *testing.T) {
	repo := &memPolicyRepo{items: []domain.InspectionPolicy{
		enabledPolicy("pol-hit", domain.PolicyScope{AccountID: "acc-1"}),
	}}
	runner := &fakeRunner{}
	hook := NewHookWithRunner(repo, runner)
	alert := testAlert()
	alert.Labels = map[string]string{} // 无 account_id
	hook.OnAlertFiring(context.Background(), alert)
	time.Sleep(30 * time.Millisecond)
	if runner.count() != 0 {
		t.Fatalf("alert without account_id must not match any policy: %d", runner.count())
	}
}

// 批次 W1g：severity/region 触发筛选专项测试。

func w1gAlert() *alertdomain.Alert {
	a := testAlert()
	a.Severity = alertdomain.SeverityP1
	a.Labels["region"] = "cn-north-4"
	return a
}

func waitRuns(t *testing.T, runner *fakeRunner, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if runner.count() >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestHookSeverityFilterMatches(t *testing.T) {
	repo := &memPolicyRepo{items: []domain.InspectionPolicy{
		enabledPolicy("pol-p1-only", domain.PolicyScope{AccountID: "acc-1", Severities: []string{"p0", "p1"}}),
		enabledPolicy("pol-p3-only", domain.PolicyScope{AccountID: "acc-1", Severities: []string{"p3"}}),
		enabledPolicy("pol-open", domain.PolicyScope{AccountID: "acc-1"}),
	}}
	runner := &fakeRunner{}
	hook := NewHookWithRunner(repo, runner)
	hook.OnAlertFiring(context.Background(), w1gAlert())
	waitRuns(t, runner, 2)
	if runner.count() != 2 {
		t.Fatalf("triggered = %d, want 2 (p1 hit + open): %+v", runner.count(), runner.calls)
	}
	for _, id := range runner.calls {
		if id == "pol-p3-only" {
			t.Fatal("p3-only policy must not match p1 alert")
		}
	}
}

func TestHookRegionFilterMatches(t *testing.T) {
	repo := &memPolicyRepo{items: []domain.InspectionPolicy{
		enabledPolicy("pol-north", domain.PolicyScope{AccountID: "acc-1", Regions: []string{"cn-north-4"}}),
		enabledPolicy("pol-south", domain.PolicyScope{AccountID: "acc-1", Regions: []string{"cn-south-1"}}),
	}}
	runner := &fakeRunner{}
	hook := NewHookWithRunner(repo, runner)
	hook.OnAlertFiring(context.Background(), w1gAlert())
	waitRuns(t, runner, 1)
	if runner.count() != 1 || runner.calls[0] != "pol-north" {
		t.Fatalf("triggered = %+v, want only pol-north", runner.calls)
	}
}

func TestHookRegionFilterMissingLabelNoMatch(t *testing.T) {
	repo := &memPolicyRepo{items: []domain.InspectionPolicy{
		enabledPolicy("pol-north", domain.PolicyScope{AccountID: "acc-1", Regions: []string{"cn-north-4"}}),
	}}
	runner := &fakeRunner{}
	hook := NewHookWithRunner(repo, runner)
	alert := w1gAlert()
	delete(alert.Labels, "region")
	hook.OnAlertFiring(context.Background(), alert)
	// 无 region 标签不匹配非空筛选——宁可少触发。
	time.Sleep(150 * time.Millisecond)
	if runner.count() != 0 {
		t.Fatalf("triggered = %d, want 0", runner.count())
	}
}

func TestHookEmptySeverityRegionBackwardCompatible(t *testing.T) {
	// 空 severities/regions（存量策略 JSON 无此两键）匹配语义与扩展前一致。
	repo := &memPolicyRepo{items: []domain.InspectionPolicy{
		enabledPolicy("pol-legacy", domain.PolicyScope{AccountID: "acc-1"}),
	}}
	runner := &fakeRunner{}
	hook := NewHookWithRunner(repo, runner)
	alert := testAlert() // 无 severity 显式设置、无 region 标签
	hook.OnAlertFiring(context.Background(), alert)
	waitRuns(t, runner, 1)
	if runner.count() != 1 {
		t.Fatalf("legacy open scope must match: %d", runner.count())
	}
}

func TestPolicyValidateRejectsInvalidSeverity(t *testing.T) {
	p := enabledPolicy("pol-x", domain.PolicyScope{AccountID: "acc-1", Severities: []string{"critical"}})
	if err := p.Validate(); err != domain.ErrInvalidArgument {
		t.Fatalf("invalid severity must be rejected: %v", err)
	}
	p2 := enabledPolicy("pol-y", domain.PolicyScope{AccountID: "acc-1", Severities: []string{"p0", "info"}})
	if err := p2.Validate(); err != nil {
		t.Fatalf("valid severities must pass: %v", err)
	}
}
