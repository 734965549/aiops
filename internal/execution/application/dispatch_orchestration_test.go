package application

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
)

type fakeAgentTaskRepo struct {
	*fakeTaskRepo
	dispatchable *domain.Task
	stepsOf      *fakeStepRepo
}

// 批次 13 步骤驱动发现模拟：任务可调度状态+存在本介体 pending 步骤。
// fake 需访问步骤仓——orchestrationFixture 注入。
func (r *fakeAgentTaskRepo) FindTasksWithStepsOnMedium(_ context.Context, mediumID string, stepStatus domain.StepStatus, limit int) ([]domain.Task, error) {
	out := []domain.Task{}
	for _, t := range r.byID {
		if t.Status != domain.StatusPendingExecute && t.Status != domain.StatusRunning &&
			t.Status != domain.StatusRollbackRunning {
			continue
		}
		hasPendingOnMedium := false
		if r.stepsOf != nil {
			for _, st := range r.stepsOf.rows {
				if st.TaskID == t.ID && st.MediumID == mediumID && st.Status == stepStatus {
					hasPendingOnMedium = true
					break
				}
			}
		}
		if hasPendingOnMedium {
			out = append(out, *t)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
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

// ReleaseIfExpired fake 与原子条件语义对齐：仅 active 且已过期才置 released。
func (r *fakeLeaseRepo) ReleaseIfExpired(_ context.Context, leaseID string, releasedAt, now time.Time) (bool, error) {
	l, ok := r.byID[leaseID]
	if !ok || l.Status != domain.LeaseActive || l.ExpiresAt.After(now) {
		return false, nil
	}
	l.Status = domain.LeaseReleased
	l.ReleasedAt = &releasedAt
	l.UpdatedAt = now
	return true, nil
}

// RenewActive fake 与原子和条件语义对齐：仅 active 且未过期才推进 expires_at。
func (r *fakeLeaseRepo) RenewActive(_ context.Context, leaseID string, newExpiresAt, now time.Time) (bool, error) {
	l, ok := r.byID[leaseID]
	if !ok || l.Status != domain.LeaseActive || !l.ExpiresAt.After(now) {
		return false, nil
	}
	l.ExpiresAt = newExpiresAt
	l.UpdatedAt = now
	return true, nil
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
	steps := newFakeStepRepo()
	tasks := &fakeAgentTaskRepo{fakeTaskRepo: newFakeTaskRepo(), stepsOf: steps}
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
	// 批次 13 现实镜像：迁移 0096 回填+展开层物化后，步骤恒携 medium_id
	// 与显式依赖（legacy 线性链合成）——种子数据按物化后形态构造。
	depsOf := map[string][]string{"step-1": {}, "step-2": {"step-1"}}
	for i, id := range []string{"step-1", "step-2"} {
		_ = steps.Create(context.Background(), &domain.Step{
			ID: id, TaskID: "task-orch", StepOrder: i + 1, Name: id,
			ActionType: "command", Status: domain.StepPending, CommandSpecID: "spec-a",
			MediumID: "med-1", DependsOn: depsOf[id],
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
	// 批次 13 物化现实：相位内独立成链（回滚链绝不依赖正向步骤——
	// fail-fast 未运行的正向依赖会永远阻塞回滚），逐步携带 medium_id。
	rows := []domain.Step{
		// fail-fast 遗留 forward pending——回滚相位绝不能被调度。
		{ID: "fwd-leftover", TaskID: "task-rborch", StepOrder: 2, Name: "遗留正向",
			ActionType: "command", Status: domain.StepPending, Phase: domain.StepPhaseForward,
			MediumID:      "med-1",
			CommandSpecID: "spec-a", CommandTemplate: "echo {msg}", Arguments: map[string]any{"msg": "hi"},
			CreatedAt: now, UpdatedAt: now},
		{ID: "rb-1", TaskID: "task-rborch", StepOrder: 4, Name: "回滚: 重启", ActionType: "command",
			Status: domain.StepPending, Phase: domain.StepPhaseRollback, MediumID: "med-1",
			CommandSpecID:   "spec-a",
			CommandTemplate: "echo {msg}", Arguments: map[string]any{"msg": "hi"}, CreatedAt: now, UpdatedAt: now},
		{ID: "rb-2", TaskID: "task-rborch", StepOrder: 5, Name: "回滚: 扩容", ActionType: "command",
			Status: domain.StepPending, Phase: domain.StepPhaseRollback, MediumID: "med-1",
			DependsOn: []string{"rb-1"}, CommandSpecID: "spec-a",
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

// seedDAGTask 钻石 DAG 种子：1→{2,3}→4，全步 med-1。
// 返回任务 ID 与步骤 ID 映射（order→id）。
func seedDAGTask(tasks *fakeAgentTaskRepo, steps *fakeStepRepo) {
	now := time.Now()
	task := &domain.Task{
		ID: "task-dag", Name: "DAG编排", Status: domain.StatusPendingExecute,
		ExecutionMode: domain.ModeAgent, MediumID: "med-1", DispatchStatus: domain.DispatchPending,
		OperationType: domain.OpCommand, RiskLevel: domain.RiskLow, CreatedAt: now, UpdatedAt: now,
	}
	_ = tasks.Create(context.Background(), task)
	type stepSeed struct {
		id    string
		order int
		deps  []string
	}
	for _, ss := range []stepSeed{
		{"dag-1", 1, nil},
		{"dag-2", 2, []string{"dag-1"}},
		{"dag-3", 3, []string{"dag-1"}},
		{"dag-4", 4, []string{"dag-2", "dag-3"}},
	} {
		_ = steps.Create(context.Background(), &domain.Step{
			ID: ss.id, TaskID: "task-dag", StepOrder: ss.order, Name: ss.id,
			ActionType: "command", Status: domain.StepPending, CommandSpecID: "spec-a",
			MediumID: "med-1", DependsOn: ss.deps,
			CommandTemplate: "echo {msg}", Arguments: map[string]any{"msg": "hi"},
			CreatedAt: now, UpdatedAt: now,
		})
	}
}

func reportStep(t *testing.T, svc *DispatchService, agent *domain.ExecutionAgent, taskID, leaseID, stepID, status string, exitCode int) {
	t.Helper()
	if _, err := svc.ReportResult(context.Background(), agent, taskID, ReportResultInput{
		LeaseID: leaseID, StepID: stepID, Status: status, ExitCode: exitCode,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDAGParallelBranchesLeaseConcurrently(t *testing.T) {
	// DAG 并行核心钉扎：dag-1 完成前 dag-2/3 不可租（依赖门）；
	// dag-1 成功后 dag-2 租出且仍在途时，dag-3 必须仍可租（并行派发——
	// 旧机制 dispatch_status=leased 会阻塞第二次租约，此测试即回归守卫）。
	svc, tasks, steps, agent := orchestrationFixture()
	seedDAGTask(tasks, steps)
	ctx := context.Background()

	first := leaseAndReport(t, svc, agent, "task-dag")
	if first.StepID != "dag-1" {
		t.Fatalf("only root step leasable initially, got %s", first.StepID)
	}
	// 依赖门：dag-1 在途未决时，第二次租约必须为空（dag-2/3 依赖未满足）。
	leased, err := svc.Lease(ctx, agent)
	if err != nil {
		t.Fatal(err)
	}
	if leased.TaskID != "" {
		t.Fatalf("dependent steps must stay gated while root running, got %s", leased.StepID)
	}
	reportStep(t, svc, agent, "task-dag", first.LeaseID, first.StepID, "success", 0)

	// 并行派发：dag-2 租出后在途，dag-3 必须仍可被租。
	second := leaseAndReport(t, svc, agent, "task-dag")
	if second.StepID != "dag-2" {
		t.Fatalf("expected dag-2 (order asc), got %s", second.StepID)
	}
	third := leaseAndReport(t, svc, agent, "task-dag")
	if third.StepID != "dag-3" {
		t.Fatalf("parallel branch dag-3 must be leasable while dag-2 in flight, got %q", third.StepID)
	}
	// 扇入门：双分支在途/未决时 dag-4 不可租。
	leased, err = svc.Lease(ctx, agent)
	if err != nil {
		t.Fatal(err)
	}
	if leased.TaskID != "" {
		t.Fatalf("fan-in step must stay gated, got %s", leased.StepID)
	}
	reportStep(t, svc, agent, "task-dag", second.LeaseID, second.StepID, "success", 0)
	// dag-3 仍在途——dag-4 半满足仍不可租。
	leased, err = svc.Lease(ctx, agent)
	if err != nil {
		t.Fatal(err)
	}
	if leased.TaskID != "" {
		t.Fatalf("fan-in must wait both branches, got %s", leased.StepID)
	}
	reportStep(t, svc, agent, "task-dag", third.LeaseID, third.StepID, "success", 0)

	fourth := leaseAndReport(t, svc, agent, "task-dag")
	if fourth.StepID != "dag-4" {
		t.Fatalf("fan-in step must unlock after both branches, got %q", fourth.StepID)
	}
	reportStep(t, svc, agent, "task-dag", fourth.LeaseID, fourth.StepID, "success", 0)
	task := tasks.byID["task-dag"]
	if task.Status != domain.StatusSuccess {
		t.Fatalf("dag task must reach success, got %s", task.Status)
	}
}

func TestDAGFailFastDrainSemantics(t *testing.T) {
	// drain 语义钉扎：dag-2 失败时 dag-3 在途——任务不得立即终态化
	// （旧逻辑 in.success=false 即终态会留置在途步骤成孤儿）；
	// dag-3 落账后无新增可执行（fail-fast 门+dag-4 依赖失败双重封锁）才终态 failed。
	svc, tasks, steps, agent := orchestrationFixture()
	seedDAGTask(tasks, steps)

	first := leaseAndReport(t, svc, agent, "task-dag")
	reportStep(t, svc, agent, "task-dag", first.LeaseID, first.StepID, "success", 0)
	second := leaseAndReport(t, svc, agent, "task-dag")
	third := leaseAndReport(t, svc, agent, "task-dag")

	if _, err := svc.ReportResult(context.Background(), agent, "task-dag", ReportResultInput{
		LeaseID: second.LeaseID, StepID: second.StepID, Status: "failed", ExitCode: 1, ResultSummary: "branch boom",
	}); err != nil {
		t.Fatal(err)
	}
	task := tasks.byID["task-dag"]
	if task.Status != domain.StatusRunning {
		t.Fatalf("in-flight sibling must drain — task must stay running, got %s", task.Status)
	}
	if task.FinishedAt != nil {
		t.Fatal("task must not finish while sibling branch in flight")
	}
	// fail-fast 门：相位有失败后 dag-4 即使依赖将来满足也不再派发；
	// 此时无新增租约（dag-3 在途不算）。
	leased, err := svc.Lease(context.Background(), agent)
	if err != nil {
		t.Fatal(err)
	}
	if leased.TaskID != "" {
		t.Fatalf("fail-fast gate must block new dispatch, got %s", leased.StepID)
	}
	reportStep(t, svc, agent, "task-dag", third.LeaseID, third.StepID, "success", 0)
	task = tasks.byID["task-dag"]
	if task.Status != domain.StatusFailed {
		t.Fatalf("phase failure must terminate as failed after drain, got %s", task.Status)
	}
	// 失败文案溯源到失败源步骤而非 drain 收尾步骤（dag-3 成功无错误文案）。
	if !strings.Contains(task.ErrorMessage, "branch boom") {
		t.Fatalf("error message must trace to failed source step, got %q", task.ErrorMessage)
	}
	stepRows, _ := steps.ListByTaskID(context.Background(), "task-dag")
	for _, st := range stepRows {
		if st.ID == "dag-4" && st.Status != domain.StepPending {
			t.Fatalf("blocked fan-in step must remain pending (never dispatched), got %s", st.Status)
		}
	}
}

func TestDAGCrossMediumStepIsolation(t *testing.T) {
	// 跨介体隔离钉扎：med-2 步骤对 med-1 的 agent 不可见；
	// 跨介体并行分支各自被本介体发现。
	svc, tasks, steps, agent := orchestrationFixture()
	now := time.Now()
	task := &domain.Task{
		ID: "task-xmed", Name: "跨介体", Status: domain.StatusPendingExecute,
		ExecutionMode: domain.ModeMixed, MediumID: "med-1", DispatchStatus: domain.DispatchPending,
		OperationType: domain.OpCommand, RiskLevel: domain.RiskLow, CreatedAt: now, UpdatedAt: now,
	}
	_ = tasks.Create(context.Background(), task)
	_ = steps.Create(context.Background(), &domain.Step{
		ID: "xm-1", TaskID: "task-xmed", StepOrder: 1, Name: "本介体",
		ActionType: "command", Status: domain.StepPending, CommandSpecID: "spec-a",
		MediumID: "med-1", CommandTemplate: "echo {msg}", Arguments: map[string]any{"msg": "hi"},
		CreatedAt: now, UpdatedAt: now,
	})
	_ = steps.Create(context.Background(), &domain.Step{
		ID: "xm-2", TaskID: "task-xmed", StepOrder: 2, Name: "他介体",
		ActionType: "command", Status: domain.StepPending, CommandSpecID: "spec-a",
		MediumID: "med-2", CommandTemplate: "echo {msg}", Arguments: map[string]any{"msg": "hi"},
		CreatedAt: now, UpdatedAt: now,
	})
	leased := leaseAndReport(t, svc, agent, "task-xmed")
	if leased.StepID != "xm-1" {
		t.Fatalf("agent must only see own-medium steps, got %s", leased.StepID)
	}
	// 本介体唯一步骤租出后——xm-2 永不可见此 agent（并行分支待他介体 worker）。
	next, err := svc.Lease(context.Background(), agent)
	if err != nil {
		t.Fatal(err)
	}
	if next.TaskID != "" {
		t.Fatalf("other-medium step must never lease to this agent, got %s", next.StepID)
	}
}
