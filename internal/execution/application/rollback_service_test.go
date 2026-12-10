package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/execution/domain"
)

// fakeTaskRepo 扩展 RollbackTransactor（批次 8）：组合 task+step fake 模拟事务语义。
func (r *fakeTaskRepo) CreateStepsAndTransition(ctx context.Context, taskID string, steps []domain.Step, fromStatus, toStatus domain.TaskStatus, mutator func(*domain.Task)) (*domain.Task, error) {
	if r.steps == nil {
		return nil, domain.ErrInvalidArgument
	}
	for i := range steps {
		if err := r.steps.Create(ctx, &steps[i]); err != nil {
			return nil, err
		}
	}
	return r.UpdateStatusIf(ctx, taskID, fromStatus, toStatus, mutator)
}

func (r *fakeTaskRepo) DeletePendingStepsAndTransition(ctx context.Context, taskID string, phase domain.StepPhase, fromStatus, toStatus domain.TaskStatus, mutator func(*domain.Task)) (*domain.Task, error) {
	if r.steps == nil {
		return nil, domain.ErrInvalidArgument
	}
	r.steps.mu.Lock()
	kept := r.steps.rows[:0]
	for _, st := range r.steps.rows {
		if st.TaskID == taskID && st.Phase == phase && st.Status == domain.StepPending {
			continue
		}
		kept = append(kept, st)
	}
	r.steps.rows = kept
	r.steps.mu.Unlock()
	return r.UpdateStatusIf(ctx, taskID, fromStatus, toStatus, mutator)
}

type rollbackFixture struct {
	tasks   *fakeTaskRepo
	steps   *fakeStepRepo
	specs   *fakeSpecRepo
	service *TaskService
}

func newRollbackFixture(t *testing.T) *rollbackFixture {
	t.Helper()
	tasks := newFakeTaskRepo()
	steps := newFakeStepRepo()
	tasks.steps = steps
	specs := &fakeSpecRepo{byID: map[string]*domain.CommandSpec{
		"spec-rb": {
			CommandSpecID: "spec-rb", Name: "rollback spec", ActionType: "command",
			MediumTypes: []string{"cloud"}, RiskLevel: domain.RiskLow,
			CommandTemplate: "echo rollback {replicas}", Enabled: true,
			ArgumentSchema: map[string]any{"type": "object", "properties": map[string]any{"replicas": map[string]any{"type": "integer"}}},
		},
	}}
	svc := NewTaskService(tasks, steps, &fakeTaskCreator{tasks: tasks, steps: steps}, nil, nil, nil, nil, nil, specs)
	return &rollbackFixture{tasks: tasks, steps: steps, specs: specs, service: svc}
}

func seedFailedAgentTask(t *testing.T, fx *rollbackFixture) {
	t.Helper()
	now := fx.service.now()
	task := &domain.Task{
		ID: "task-rb", Name: "scale", SourceType: domain.SourceAlert, SourceID: "alert-1",
		OperationType: domain.OperationType("scale"), RiskLevel: domain.RiskMedium,
		Status: domain.StatusFailed, ExecutionMode: domain.ModeAgent, MediumID: "med-1",
		CreatedAt: now, UpdatedAt: now,
	}
	if err := fx.tasks.Create(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	forward := []domain.Step{
		{ID: "step-1", TaskID: "task-rb", StepOrder: 1, Name: "扩容", ActionType: "command",
			Status: domain.StepSuccess, Phase: domain.StepPhaseForward,
			RollbackPlan: map[string]any{"description": "恢复副本数", "command_spec_id": "spec-rb", "parameters": map[string]any{"replicas": 2}}},
		{ID: "step-2", TaskID: "task-rb", StepOrder: 2, Name: "只读诊断", ActionType: "command",
			Status: domain.StepSuccess, Phase: domain.StepPhaseForward,
			RollbackPlan: map[string]any{"description": "只读无需回滚"}},
		{ID: "step-3", TaskID: "task-rb", StepOrder: 3, Name: "重启", ActionType: "command",
			Status: domain.StepFailed, Phase: domain.StepPhaseForward},
	}
	for i := range forward {
		if err := fx.steps.Create(context.Background(), &forward[i]); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInitiateRollbackHappyPath(t *testing.T) {
	fx := newRollbackFixture(t)
	seedFailedAgentTask(t, fx)
	out, err := fx.service.InitiateRollback(context.Background(), "task-rb", Actor{UserID: "u1"})
	if err != nil {
		t.Fatalf("initiate: %v", err)
	}
	if out.Task.Status != string(domain.StatusRollbackPending) {
		t.Fatalf("task status = %s, want rollback_pending", out.Task.Status)
	}
	if len(out.ExecutableStep) != 1 || len(out.AdvisoryStep) != 1 {
		t.Fatalf("coverage executable=%d advisory=%d, want 1/1", len(out.ExecutableStep), len(out.AdvisoryStep))
	}
	// 物化步骤：phase=rollback、step_order 续 max+1、逆序引用。
	var rb *domain.Step
	for i := range fx.steps.rows {
		if fx.steps.rows[i].Phase == domain.StepPhaseRollback {
			rb = &fx.steps.rows[i]
		}
	}
	if rb == nil {
		t.Fatal("no rollback step materialized")
	}
	if rb.StepOrder != 4 {
		t.Fatalf("rollback step_order = %d, want 4 (max 3 + 1)", rb.StepOrder)
	}
	if rb.CommandSpecID != "spec-rb" || rb.CommandTemplate == "" {
		t.Fatal("rollback step must snapshot spec template")
	}
	if rb.Status != domain.StepPending {
		t.Fatal("rollback step must start pending")
	}
	if !strings.HasPrefix(rb.Name, "回滚: ") {
		t.Fatalf("rollback step name = %q", rb.Name)
	}
	if forID, _ := rb.RollbackPlan["rollback_for_step_id"].(string); forID != "step-1" {
		t.Fatalf("rollback_for_step_id = %q, want step-1", forID)
	}
}

func TestInitiateRollbackReverseOrder(t *testing.T) {
	fx := newRollbackFixture(t)
	seedFailedAgentTask(t, fx)
	// step-2 也改为可执行 → 两个回滚步骤，先物化 step_order 大者。
	for i := range fx.steps.rows {
		if fx.steps.rows[i].ID == "step-2" {
			fx.steps.rows[i].RollbackPlan = map[string]any{"command_spec_id": "spec-rb", "parameters": map[string]any{"replicas": 1}}
		}
	}
	if _, err := fx.service.InitiateRollback(context.Background(), "task-rb", Actor{UserID: "u1"}); err != nil {
		t.Fatalf("initiate: %v", err)
	}
	rollbackSteps := []domain.Step{}
	for _, st := range fx.steps.rows {
		if st.Phase == domain.StepPhaseRollback {
			rollbackSteps = append(rollbackSteps, st)
		}
	}
	if len(rollbackSteps) != 2 {
		t.Fatalf("materialized %d rollback steps, want 2", len(rollbackSteps))
	}
	first, second := rollbackSteps[0], rollbackSteps[1]
	if first.StepOrder == 4 {
		if fid, _ := first.RollbackPlan["rollback_for_step_id"].(string); fid != "step-2" {
			t.Fatalf("first rollback (order 4) undoes %q, want step-2 (latest first)", fid)
		}
		if fid, _ := second.RollbackPlan["rollback_for_step_id"].(string); fid != "step-1" {
			t.Fatalf("second rollback (order 5) undoes %q, want step-1", fid)
		}
	} else {
		t.Fatalf("rollback step orders = %d,%d, want 4,5", first.StepOrder, second.StepOrder)
	}
}

func TestInitiateRollbackRejections(t *testing.T) {
	fx := newRollbackFixture(t)
	seedFailedAgentTask(t, fx)
	ctx := context.Background()

	// 非 failed 状态拒绝。
	task, _ := fx.tasks.GetByID(ctx, "task-rb")
	task.Status = domain.StatusRunning
	_ = fx.tasks.Update(ctx, task)
	if _, err := fx.service.InitiateRollback(ctx, "task-rb", Actor{}); err == nil {
		t.Fatal("running task must reject rollback")
	}
	task.Status = domain.StatusFailed
	task.ExecutionMode = domain.ExecutionMode("manual")
	_ = fx.tasks.Update(ctx, task)
	if _, err := fx.service.InitiateRollback(ctx, "task-rb", Actor{}); err == nil {
		t.Fatal("non-agent task must reject rollback")
	}
	task.ExecutionMode = domain.ModeAgent
	_ = fx.tasks.Update(ctx, task)
}

func TestInitiateRollbackZeroExecutable(t *testing.T) {
	fx := newRollbackFixture(t)
	seedFailedAgentTask(t, fx)
	// 全部 success 步骤仅建议性文本。
	for i := range fx.steps.rows {
		if fx.steps.rows[i].Status == domain.StepSuccess {
			fx.steps.rows[i].RollbackPlan = map[string]any{"description": "advisory only"}
		}
	}
	if _, err := fx.service.InitiateRollback(context.Background(), "task-rb", Actor{}); err == nil ||
		!strings.Contains(err.Error(), "advisory") {
		t.Fatalf("zero executable must fail with advisory hint, got %v", err)
	}
}

func TestInitiateRollbackBrokenSpecFailsClosed(t *testing.T) {
	fx := newRollbackFixture(t)
	seedFailedAgentTask(t, fx)
	fx.specs.byID["spec-rb"].Enabled = false
	if _, err := fx.service.InitiateRollback(context.Background(), "task-rb", Actor{}); err == nil {
		t.Fatal("disabled spec must fail initiation (fail-closed)")
	}
}

func TestConfirmAndCancelRollback(t *testing.T) {
	fx := newRollbackFixture(t)
	seedFailedAgentTask(t, fx)
	ctx := context.Background()
	if _, err := fx.service.InitiateRollback(ctx, "task-rb", Actor{UserID: "u1"}); err != nil {
		t.Fatalf("initiate: %v", err)
	}

	// CONFIRM 文本强校验。
	if _, err := fx.service.ConfirmRollback(ctx, "task-rb", Actor{UserID: "u1"}, "confirm"); err == nil {
		t.Fatal("lowercase confirm must reject")
	}
	dto, err := fx.service.ConfirmRollback(ctx, "task-rb", Actor{UserID: "u1"}, "CONFIRM")
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if dto.Status != string(domain.StatusRollbackRunning) {
		t.Fatalf("status = %s, want rollback_running", dto.Status)
	}
}

func TestCancelRollbackDeletesPendingSteps(t *testing.T) {
	fx := newRollbackFixture(t)
	seedFailedAgentTask(t, fx)
	ctx := context.Background()
	if _, err := fx.service.InitiateRollback(ctx, "task-rb", Actor{UserID: "u1"}); err != nil {
		t.Fatalf("initiate: %v", err)
	}
	dto, err := fx.service.CancelRollback(ctx, "task-rb", Actor{UserID: "u1"})
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if dto.Status != string(domain.StatusFailed) {
		t.Fatalf("status = %s, want failed", dto.Status)
	}
	for _, st := range fx.steps.rows {
		if st.Phase == domain.StepPhaseRollback {
			t.Fatal("pending rollback steps must be deleted on cancel")
		}
	}
	// 放弃后可重新发起。
	if _, err := fx.service.InitiateRollback(ctx, "task-rb", Actor{UserID: "u1"}); err != nil {
		t.Fatalf("re-initiate after cancel: %v", err)
	}
}
