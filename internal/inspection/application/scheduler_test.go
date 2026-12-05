package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/inspection/domain"
)

func newSchedulerFixture(policies []domain.InspectionPolicy) (*SchedulerWorker, *testRunRepo) {
	policyRepo := &testPolicyRepo{list: policies}
	runRepo := &testRunRepo{}
	findingRepo := &testFindingRepo{}
	recRepo := &testRecRepo{}
	uow := &testArtifactUOW{repos: domain.ArtifactRepositories{
		Runs: runRepo, Findings: findingRepo, Recommendations: recRepo,
	}}
	runSvc := NewRunService(policyRepo, runRepo, findingRepo, recRepo, testAnalyzer{}, nil, uow, nil, nil, nil, nil)
	return NewSchedulerWorker(policyRepo, runRepo, runSvc), runRepo
}

func schedulablePolicy(id string, schedule string) domain.InspectionPolicy {
	return domain.InspectionPolicy{
		PolicyID: id, Name: "巡检", Enabled: true, Schedule: schedule,
		Scope:  domain.PolicyScope{AccountID: "acc-1", Provider: "huawei_cloud"},
		Checks: []string{domain.CheckMetricsCPU}, AgentProfile: "sre_default",
	}
}

func TestSchedulerScanTriggersScheduledRun(t *testing.T) {
	policy := schedulablePolicy("pol-1", "*/5 * * * *")
	worker, runRepo := newSchedulerFixture([]domain.InspectionPolicy{policy})

	// 窗口 (2024-01-01 10:00, 10:06] 内含激活 10:05。
	lastTick := time.Date(2024, 1, 1, 10, 0, 0, 0, time.UTC)
	now := time.Date(2024, 1, 1, 10, 6, 0, 0, time.UTC)
	worker.scan(context.Background(), lastTick, now)
	worker.Wait()

	var scheduled *domain.InspectionRun
	for _, run := range runRepo.items {
		if run.PolicyID == "pol-1" {
			cp := *run
			scheduled = &cp
		}
	}
	if scheduled == nil {
		t.Fatal("expected a scheduled run created")
	}
	if scheduled.TriggerType != domain.TriggerScheduled {
		t.Fatalf("expected trigger_type=scheduled, got %q", scheduled.TriggerType)
	}
}

func TestSchedulerScanDeduplicatesWithinSameActivation(t *testing.T) {
	policy := schedulablePolicy("pol-1", "*/5 * * * *")
	worker, runRepo := newSchedulerFixture([]domain.InspectionPolicy{policy})

	lastTick := time.Date(2024, 1, 1, 10, 0, 0, 0, time.UTC)
	now := time.Date(2024, 1, 1, 10, 6, 0, 0, time.UTC)
	worker.scan(context.Background(), lastTick, now)
	worker.Wait()
	first := len(runRepo.items)
	if first != 1 {
		t.Fatalf("expected exactly 1 run after first scan, got %d", first)
	}

	// 相同窗口重复扫描（多实例/重试场景）：同激活已存在 scheduled 运行，不再触发。
	worker.scan(context.Background(), lastTick, now)
	worker.Wait()
	if got := len(runRepo.items); got != 1 {
		t.Fatalf("expected dedup to keep 1 run, got %d", got)
	}
}

func TestSchedulerScanNoActivationInWindow(t *testing.T) {
	policy := schedulablePolicy("pol-1", "*/5 * * * *")
	worker, runRepo := newSchedulerFixture([]domain.InspectionPolicy{policy})

	// 窗口 (10:01, 10:04] 内无 */5 激活。
	lastTick := time.Date(2024, 1, 1, 10, 1, 0, 0, time.UTC)
	now := time.Date(2024, 1, 1, 10, 4, 0, 0, time.UTC)
	worker.scan(context.Background(), lastTick, now)
	worker.Wait()
	if got := len(runRepo.items); got != 0 {
		t.Fatalf("expected no run without activation, got %d", got)
	}
}

func TestSchedulerScanSkipsInvalidCronAndEmptySchedule(t *testing.T) {
	p1 := schedulablePolicy("pol-bad", "not-a-cron")
	p2 := schedulablePolicy("pol-empty", "")
	worker, runRepo := newSchedulerFixture([]domain.InspectionPolicy{p1, p2})

	lastTick := time.Date(2024, 1, 1, 10, 0, 0, 0, time.UTC)
	now := time.Date(2024, 1, 1, 11, 0, 0, 0, time.UTC)
	worker.scan(context.Background(), lastTick, now)
	worker.Wait()
	if got := len(runRepo.items); got != 0 {
		t.Fatalf("expected no runs for invalid/empty schedules, got %d", got)
	}
}

func TestSchedulerScanOverlapPreventedByInflight(t *testing.T) {
	policy := schedulablePolicy("pol-1", "*/5 * * * *")
	worker, runRepo := newSchedulerFixture([]domain.InspectionPolicy{policy})
	// 预占 in-flight：上一轮仍在执行时本轮跳过。
	worker.inflight["pol-1"] = true

	lastTick := time.Date(2024, 1, 1, 10, 0, 0, 0, time.UTC)
	now := time.Date(2024, 1, 1, 10, 6, 0, 0, time.UTC)
	worker.scan(context.Background(), lastTick, now)
	worker.Wait()
	if got := len(runRepo.items); got != 0 {
		t.Fatalf("expected no run while policy in-flight, got %d", got)
	}
}

func TestPolicyServiceCreateRejectsInvalidCron(t *testing.T) {
	svc := NewPolicyService(&memPolicyRepo{items: map[string]*domain.InspectionPolicy{}}, &fakeApplicationCatalog{}, NoopAuditRecorder{})
	_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreatePolicyInput{
		Name: "bad cron", Schedule: "not-a-cron",
		Scope:  PolicyScopeDTO{AccountID: "acc-1"},
		Checks: []string{domain.CheckMetricsCPU},
	})
	if err == nil {
		t.Fatal("expected invalid cron rejected at create")
	}
}

func TestPolicyServiceCreateAcceptsValidCron(t *testing.T) {
	svc := NewPolicyService(&memPolicyRepo{items: map[string]*domain.InspectionPolicy{}}, &fakeApplicationCatalog{}, NoopAuditRecorder{})
	_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreatePolicyInput{
		Name: "good cron", Schedule: "*/5 * * * *",
		Scope:  PolicyScopeDTO{AccountID: "acc-1"},
		Checks: []string{domain.CheckMetricsCPU},
	})
	if err != nil {
		t.Fatalf("expected valid cron accepted, got %v", err)
	}
}
