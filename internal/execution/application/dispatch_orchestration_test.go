package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
)

type fakeAgentTaskRepo struct {
	*fakeTaskRepo
	dispatchable *domain.Task
}

func (r *fakeAgentTaskRepo) FindDispatchableTask(_ context.Context, mediumID string) (*domain.Task, error) {
	for _, t := range r.byID {
		if t.ExecutionMode == domain.ModeAgent && t.MediumID == mediumID &&
			t.DispatchStatus == domain.DispatchPending &&
			(t.Status == domain.StatusPendingExecute || t.Status == domain.StatusRunning ||
				t.Status == domain.StatusRollbackRunning) {
			cp := *t
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

type fakeLeaseRepo struct {
	byID map[string]*domain.ExecutionLease
}

func newFakeLeaseRepo() *fakeLeaseRepo {
	return &fakeLeaseRepo{byID: map[string]*domain.ExecutionLease{}}
}
func (r *fakeLeaseRepo) Create(_ context.Context, lease *domain.ExecutionLease) error {
	cp := *lease
	r.byID[lease.LeaseID] = &cp
	return nil
}
func (r *fakeLeaseRepo) Update(_ context.Context, lease *domain.ExecutionLease) error {
	cp := *lease
	r.byID[lease.LeaseID] = &cp
	return nil
}
func (r *fakeLeaseRepo) GetByID(_ context.Context, leaseID string) (*domain.ExecutionLease, error) {
	if l, ok := r.byID[leaseID]; ok {
		cp := *l
		return &cp, nil
	}
	return nil, domain.ErrNotFound
}
func (r *fakeLeaseRepo) ListExpiredActive(_ context.Context, now time.Time) ([]domain.ExecutionLease, error) {
	out := []domain.ExecutionLease{}
	for _, l := range r.byID {
		if l.Status == domain.LeaseActive && !l.ExpiresAt.After(now) {
			out = append(out, *l)
		}
	}
	return out, nil
}

func (r *fakeLeaseRepo) GetActiveByTask(_ context.Context, taskID string) (*domain.ExecutionLease, error) {
	for _, l := range r.byID {
		if l.TaskID == taskID && l.Status == domain.LeaseActive {
			cp := *l
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

type fakeLogRepo struct{}

func (fakeLogRepo) Create(context.Context, *domain.LogStreamEntry) error { return nil }
func (fakeLogRepo) ListByTaskStep(context.Context, string, string) ([]domain.LogStreamEntry, error) {
	return nil, nil
}

func orchestrationFixture() (*DispatchService, *fakeAgentTaskRepo, *fakeStepRepo, *domain.ExecutionAgent) {
	tasks := &fakeAgentTaskRepo{fakeTaskRepo: newFakeTaskRepo()}
	steps := newFakeStepRepo()
	media := &fakeMediumLister{media: []domain.ExecutionMedium{
		{MediumID: "med-1", MediumType: "jumpbox", Enabled: true, MaxRiskLevel: domain.RiskHigh},
	}}
	specs := &fakeSpecReader{specs: map[string]*domain.CommandSpec{
		"spec-a": {
			CommandSpecID: "spec-a", Name: "步骤", MediumTypes: []string{"jumpbox"},
			Enabled: true, TimeoutSeconds: 60, CommandTemplate: "echo {msg}",
			RiskLevel: domain.RiskLow,
		},
	}}
	svc := NewDispatchService(tasks, steps, newFakeLeaseRepo(), fakeLogRepo{}, specs, media, NoopAuditRecorder{}, 300)
	svc.now = func() time.Time { return time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC) }
	agent := &domain.ExecutionAgent{AgentID: "agent-1", MediumID: "med-1", Status: domain.AgentOnline, FreeSlots: 2}
	return svc, tasks, steps, agent
}

func seedOrchestrationTask(tasks *fakeAgentTaskRepo, steps *fakeStepRepo) {
	now := time.Now()
	task := &domain.Task{
		ID: "task-orch", Name: "编排", Status: domain.StatusPendingExecute,
		ExecutionMode: domain.ModeAgent, MediumID: "med-1", DispatchStatus: domain.DispatchPending,
		OperationType: domain.OpCommand, RiskLevel: domain.RiskLow, CreatedAt: now, UpdatedAt: now,
	}
	_ = tasks.Create(context.Background(), task)
	for i, id := range []string{"step-1", "step-2"} {
		_ = steps.Create(context.Background(), &domain.Step{
			ID: id, TaskID: "task-orch", StepOrder: i + 1, Name: id,
			ActionType: "command", Status: domain.StepPending, CommandSpecID: "spec-a",
			CommandTemplate: "echo {msg}", Arguments: map[string]any{"msg": "hi"},
			CreatedAt: now, UpdatedAt: now,
		})
	}
}

func leaseAndReport(t *testing.T, svc *DispatchService, agent *domain.ExecutionAgent, taskID string) *LeaseTaskResult {
	t.Helper()
	leased, err := svc.Lease(context.Background(), agent)
	if err != nil {
		t.Fatal(err)
	}
	if leased.TaskID == "" {
		t.Fatal("expected a leasable step")
	}
	return leased
}

func TestSequentialOrchestrationProgressesStepByStep(t *testing.T) {
	svc, tasks, steps, agent := orchestrationFixture()
	seedOrchestrationTask(tasks, steps)
	ctx := context.Background()

	first := leaseAndReport(t, svc, agent, "task-orch")
	if first.StepID == "" {
		t.Fatal("first lease empty")
	}
	// 回报第一步成功：任务保持 running，dispatch 回到 pending，不能立即终态。
	if _, err := svc.ReportResult(ctx, agent, "task-orch", ReportResultInput{
		LeaseID: first.LeaseID, StepID: first.StepID, Status: "success", ExitCode: 0,
	}); err != nil {
		t.Fatal(err)
	}
	task := tasks.byID["task-orch"]
	if task.Status != domain.StatusRunning {
		t.Fatalf("expected task running mid-orchestration, got %s", task.Status)
	}
	if task.DispatchStatus != domain.DispatchPending {
		t.Fatalf("expected dispatch pending for renewal, got %s", task.DispatchStatus)
	}
	if task.FinishedAt != nil {
		t.Fatal("task must not finish mid-orchestration")
	}

	// 第二次续约必须拿到下一步（顺序推进）。
	second := leaseAndReport(t, svc, agent, "task-orch")
	if second.StepID == first.StepID {
		t.Fatal("second lease must pick the next pending step")
	}
	if _, err := svc.ReportResult(ctx, agent, "task-orch", ReportResultInput{
		LeaseID: second.LeaseID, StepID: second.StepID, Status: "success", ExitCode: 0,
	}); err != nil {
		t.Fatal(err)
	}
	task = tasks.byID["task-orch"]
	if task.Status != domain.StatusSuccess {
		t.Fatalf("expected terminal success after final step, got %s", task.Status)
	}
	if task.FinishedAt == nil {
		t.Fatal("terminal task must carry finished_at")
	}
	stepRows, _ := steps.ListByTaskID(ctx, "task-orch")
	for _, st := range stepRows {
		if st.Status != domain.StepSuccess {
			t.Fatalf("step %s expected success, got %s", st.ID, st.Status)
		}
	}
}

func TestSequentialOrchestrationFailFast(t *testing.T) {
	svc, tasks, steps, agent := orchestrationFixture()
	seedOrchestrationTask(tasks, steps)
	ctx := context.Background()

	first := leaseAndReport(t, svc, agent, "task-orch")
	if _, err := svc.ReportResult(ctx, agent, "task-orch", ReportResultInput{
		LeaseID: first.LeaseID, StepID: first.StepID, Status: "failed", ExitCode: 1, ResultSummary: "boom",
	}); err != nil {
		t.Fatal(err)
	}
	task := tasks.byID["task-orch"]
	if task.Status != domain.StatusFailed {
		t.Fatalf("expected fail-fast terminal, got %s", task.Status)
	}
	// 后续步骤保持 pending 且不再被调度（任务已终态）。
	leased, err := svc.Lease(ctx, agent)
	if err != nil {
		t.Fatal(err)
	}
	if leased.TaskID != "" {
		t.Fatal("terminal task must not be leased again")
	}
}
func TestAgentTimelineWritebackAlertSource(t *testing.T) {
	svc, tasks, steps, agent := orchestrationFixture()
	timeline := &fakeTimeline{}
	svc.SetAlertTimelineWriter(timeline)
	seedOrchestrationTask(tasks, steps)
	// 改为 alert 来源任务
	tasks.byID["task-orch"].SourceType = domain.SourceAlert
	tasks.byID["task-orch"].SourceID = "alert-1"
	ctx := context.Background()

	first := leaseAndReport(t, svc, agent, "task-orch")
	if len(timeline.events) != 1 || timeline.events[0] != "started" {
		t.Fatalf("expected started after first lease, got %v", timeline.events)
	}
	if _, err := svc.ReportResult(ctx, agent, "task-orch", ReportResultInput{
		LeaseID: first.LeaseID, StepID: first.StepID, Status: "success", ExitCode: 0,
	}); err != nil {
		t.Fatal(err)
	}
	// 中间步不触发 finished
	if len(timeline.events) != 1 {
		t.Fatalf("mid-orchestration must not fire finished, got %v", timeline.events)
	}

	second := leaseAndReport(t, svc, agent, "task-orch")
	// 续约 lease 不重复写 started
	if len(timeline.events) != 1 {
		t.Fatalf("renewal lease must not refire started, got %v", timeline.events)
	}
	if _, err := svc.ReportResult(ctx, agent, "task-orch", ReportResultInput{
		LeaseID: second.LeaseID, StepID: second.StepID, Status: "success", ExitCode: 0,
	}); err != nil {
		t.Fatal(err)
	}
	if len(timeline.events) != 2 || timeline.events[1] != "finished" {
		t.Fatalf("expected finished at terminal, got %v", timeline.events)
	}
}

func TestAgentTimelineSkipsNonAlertSource(t *testing.T) {
	svc, tasks, steps, agent := orchestrationFixture()
	timeline := &fakeTimeline{}
	svc.SetAlertTimelineWriter(timeline)
	seedOrchestrationTask(tasks, steps) // manual 来源（无 source_type）
	ctx := context.Background()
	first := leaseAndReport(t, svc, agent, "task-orch")
	if _, err := svc.ReportResult(ctx, agent, "task-orch", ReportResultInput{
		LeaseID: first.LeaseID, StepID: first.StepID, Status: "success", ExitCode: 0,
	}); err != nil {
		t.Fatal(err)
	}
	if len(timeline.events) != 0 {
		t.Fatalf("non-alert task must not write timeline, got %v", timeline.events)
	}
}

// seedRollbackRunningTask 构造回滚相位任务：fail-fast 遗留 forward pending + 两个 rollback pending。
func seedRollbackRunningTask(tasks *fakeAgentTaskRepo, steps *fakeStepRepo) {
	now := time.Now()
	task := &domain.Task{
		ID: "task-rborch", Name: "回滚编排", Status: domain.StatusRollbackRunning,
		ExecutionMode: domain.ModeAgent, MediumID: "med-1", DispatchStatus: domain.DispatchPending,
		OperationType: domain.OpCommand, RiskLevel: domain.RiskLow, CreatedAt: now, UpdatedAt: now,
	}
	_ = tasks.Create(context.Background(), task)
	rows := []domain.Step{
		// fail-fast 遗留 forward pending——回滚相位绝不能被调度。
		{ID: "fwd-leftover", TaskID: "task-rborch", StepOrder: 2, Name: "遗留正向",
			ActionType: "command", Status: domain.StepPending, Phase: domain.StepPhaseForward,
			CommandSpecID: "spec-a", CommandTemplate: "echo {msg}", Arguments: map[string]any{"msg": "hi"},
			CreatedAt: now, UpdatedAt: now},
		{ID: "rb-1", TaskID: "task-rborch", StepOrder: 4, Name: "回滚: 重启", ActionType: "command",
			Status: domain.StepPending, Phase: domain.StepPhaseRollback, CommandSpecID: "spec-a",
			CommandTemplate: "echo {msg}", Arguments: map[string]any{"msg": "hi"}, CreatedAt: now, UpdatedAt: now},
		{ID: "rb-2", TaskID: "task-rborch", StepOrder: 5, Name: "回滚: 扩容", ActionType: "command",
			Status: domain.StepPending, Phase: domain.StepPhaseRollback, CommandSpecID: "spec-a",
			CommandTemplate: "echo {msg}", Arguments: map[string]any{"msg": "hi"}, CreatedAt: now, UpdatedAt: now},
	}
	for i := range rows {
		_ = steps.Create(context.Background(), &rows[i])
	}
}

func TestRollbackOrchestrationPhaseAwareAndTerminal(t *testing.T) {
	svc, tasks, steps, agent := orchestrationFixture()
	seedRollbackRunningTask(tasks, steps)
	ctx := context.Background()

	// 租约必须拿到 rollback 相位步骤，绝不能拿 fail-fast 遗留的 forward pending。
	first := leaseAndReport(t, svc, agent, "task-rborch")
	if first.StepID == "fwd-leftover" {
		t.Fatal("forward leftover step must never be leased during rollback phase")
	}
	if first.StepID != "rb-1" {
		t.Fatalf("first rollback lease = %s, want rb-1", first.StepID)
	}
	if _, err := svc.ReportResult(ctx, agent, "task-rborch", ReportResultInput{
		LeaseID: first.LeaseID, StepID: first.StepID, Status: "success", ExitCode: 0,
	}); err != nil {
		t.Fatal(err)
	}
	task := tasks.byID["task-rborch"]
	if task.Status != domain.StatusRollbackRunning {
		t.Fatalf("mid-rollback status = %s, want rollback_running", task.Status)
	}
	if task.DispatchStatus != domain.DispatchPending {
		t.Fatal("mid-rollback must return dispatch pending for renewal")
	}

	// 终步成功 → rolled_back；遗留 forward pending 不影响终态推导（相位收窄计数）。
	second := leaseAndReport(t, svc, agent, "task-rborch")
	if second.StepID != "rb-2" {
		t.Fatalf("second rollback lease = %s, want rb-2", second.StepID)
	}
	if _, err := svc.ReportResult(ctx, agent, "task-rborch", ReportResultInput{
		LeaseID: second.LeaseID, StepID: second.StepID, Status: "success", ExitCode: 0,
	}); err != nil {
		t.Fatal(err)
	}
	task = tasks.byID["task-rborch"]
	if task.Status != domain.StatusRolledBack {
		t.Fatalf("terminal status = %s, want rolled_back", task.Status)
	}
	if task.FinishedAt == nil {
		t.Fatal("rolled_back must carry finished_at")
	}
}

func TestRollbackOrchestrationFailureTerminal(t *testing.T) {
	svc, tasks, steps, agent := orchestrationFixture()
	seedRollbackRunningTask(tasks, steps)
	ctx := context.Background()

	first := leaseAndReport(t, svc, agent, "task-rborch")
	if _, err := svc.ReportResult(ctx, agent, "task-rborch", ReportResultInput{
		LeaseID: first.LeaseID, StepID: first.StepID, Status: "failed", ExitCode: 1, ResultSummary: "rollback boom",
	}); err != nil {
		t.Fatal(err)
	}
	task := tasks.byID["task-rborch"]
	if task.Status != domain.StatusRollbackFailed {
		t.Fatalf("status = %s, want rollback_failed", task.Status)
	}
	// rollback_failed 终态不可再调度。
	leased, err := svc.Lease(ctx, agent)
	if err != nil {
		t.Fatal(err)
	}
	if leased.TaskID == "task-rborch" {
		t.Fatal("rollback_failed task must not be leasable")
	}
}
