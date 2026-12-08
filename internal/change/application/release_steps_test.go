package application

import (
	"context"
	"testing"

	approvalapp "github.com/734965549/aiops/internal/approval/application"
	"github.com/734965549/aiops/internal/change/domain"
)

type memStepRepo struct {
	steps map[string][]domain.ReleaseStep
}

func newMemStepRepo() *memStepRepo {
	return &memStepRepo{steps: map[string][]domain.ReleaseStep{}}
}

func (r *memStepRepo) ReplaceSteps(_ context.Context, changeID string, steps []domain.ReleaseStep) error {
	r.steps[changeID] = append([]domain.ReleaseStep{}, steps...)
	return nil
}

func (r *memStepRepo) ListSteps(_ context.Context, changeID string) ([]domain.ReleaseStep, error) {
	return append([]domain.ReleaseStep{}, r.steps[changeID]...), nil
}

func (r *memStepRepo) UpdateStep(_ context.Context, step *domain.ReleaseStep) error {
	steps := r.steps[step.ChangeID]
	for i := range steps {
		if steps[i].StepNo == step.StepNo {
			steps[i] = *step
			r.steps[step.ChangeID] = steps
			return nil
		}
	}
	return domain.ErrNotFound
}

type fakeExecCreator struct {
	calls []CreateExecTaskRequest
}

func (f *fakeExecCreator) CreateTask(_ context.Context, _ Actor, req CreateExecTaskRequest) (*CreateExecTaskResult, error) {
	f.calls = append(f.calls, req)
	return &CreateExecTaskResult{TaskID: "task-1", Status: "pending_confirm"}, nil
}

func setupWithSteps(t *testing.T) (*Service, *approvalapp.Service, *fakeExecCreator) {
	t.Helper()
	svc, approvalSvc := setup(t)
	svc.SetStepRepository(newMemStepRepo())
	creator := &fakeExecCreator{}
	svc.SetExecutionTaskCreator(creator)
	return svc, approvalSvc, creator
}

func approveAndSchedule(t *testing.T, svc *Service, approvalSvc *approvalapp.Service, changeID string) {
	t.Helper()
	ctx := context.Background()
	out, err := svc.SubmitApproval(ctx, testActor(), changeID, nil)
	if err != nil {
		t.Fatalf("submit failed: %v", err)
	}
	if _, err := approvalSvc.Decide(ctx, approvalapp.Actor{UserID: "x"}, out.ApprovalID, true, ""); err != nil {
		t.Fatalf("approve failed: %v", err)
	}
	if _, err := svc.Transition(ctx, testActor(), changeID, "scheduled", ""); err != nil {
		t.Fatalf("schedule failed: %v", err)
	}
}

func defineTestSteps(t *testing.T, svc *Service, changeID string) {
	t.Helper()
	_, err := svc.DefineSteps(context.Background(), testActor(), changeID, []StepInput{
		{Name: "第一批 10%", BatchLabel: "batch-1", RunbookTemplateID: "rb-1", TargetType: "host", TargetID: "h-1"},
		{Name: "灰度观察后继续 50%", BatchLabel: "batch-2", PauseBefore: true, RunbookTemplateID: "rb-1"},
		{Name: "全量 100%", BatchLabel: "batch-3", PauseBefore: true},
	})
	if err != nil {
		t.Fatalf("define steps failed: %v", err)
	}
}

func TestDefineStepsGuard(t *testing.T) {
	svc, _, _ := setupWithSteps(t)
	c := createDraft(t, svc)
	if _, err := svc.DefineSteps(context.Background(), testActor(), c.ChangeID, nil); err == nil {
		t.Fatal("empty steps must be rejected")
	}
	if _, err := svc.DefineSteps(context.Background(), testActor(), c.ChangeID, []StepInput{{Name: "  "}}); err == nil {
		t.Fatal("blank step name must be rejected")
	}
}

func TestReleaseStepOrchestration(t *testing.T) {
	svc, approvalSvc, creator := setupWithSteps(t)
	ctx := context.Background()
	c := createDraft(t, svc)
	defineTestSteps(t, svc, c.ChangeID)
	approveAndSchedule(t, svc, approvalSvc, c.ChangeID)

	// 进入 releasing：第一步自动激活并生成执行任务。
	if _, err := svc.Transition(ctx, testActor(), c.ChangeID, "releasing", ""); err != nil {
		t.Fatalf("start releasing failed: %v", err)
	}
	steps, _ := svc.Steps(ctx, c.ChangeID)
	if steps[0].Status != domain.StepActive {
		t.Fatalf("step1 must be active, got %s", steps[0].Status)
	}
	if steps[0].ExecTaskID == "" {
		t.Fatal("step1 with runbook must generate exec task")
	}
	if len(creator.calls) != 1 || creator.calls[0].RiskLevel != "high" {
		t.Fatalf("exec task must inherit change risk level: %+v", creator.calls)
	}
	if steps[1].Status != domain.StepPending {
		t.Fatal("pause step must stay pending")
	}

	// verifying 前置拦截：步骤未完成。
	if _, err := svc.Transition(ctx, testActor(), c.ChangeID, "verifying", ""); err == nil {
		t.Fatal("verifying must be blocked while steps incomplete")
	}

	// 完成第一步：第二步 pause_before 不自动激活。
	if _, err := svc.CompleteStep(ctx, testActor(), c.ChangeID, 1); err != nil {
		t.Fatalf("complete step1 failed: %v", err)
	}
	steps, _ = svc.Steps(ctx, c.ChangeID)
	if steps[0].Status != domain.StepDone || steps[1].Status != domain.StepPending {
		t.Fatalf("pause must hold step2 pending: %+v", steps)
	}

	// 跳步恢复拦截：第三步前置未完成。
	if _, err := svc.ResumeStep(ctx, testActor(), c.ChangeID, 3); err == nil {
		t.Fatal("skip-step resume must be rejected")
	}

	// 恢复第二步。
	if _, err := svc.ResumeStep(ctx, testActor(), c.ChangeID, 2); err != nil {
		t.Fatalf("resume step2 failed: %v", err)
	}
	steps, _ = svc.Steps(ctx, c.ChangeID)
	if steps[1].Status != domain.StepActive {
		t.Fatalf("step2 must be active after resume, got %s", steps[1].Status)
	}
	if len(creator.calls) != 2 {
		t.Fatalf("step2 with runbook must generate task, calls=%d", len(creator.calls))
	}

	// 完成第二步、恢复第三步（无 runbook 不生成任务）、完成第三步。
	_, _ = svc.CompleteStep(ctx, testActor(), c.ChangeID, 2)
	_, _ = svc.ResumeStep(ctx, testActor(), c.ChangeID, 3)
	if len(creator.calls) != 2 {
		t.Fatal("step3 without runbook must not generate task")
	}
	if _, err := svc.CompleteStep(ctx, testActor(), c.ChangeID, 3); err != nil {
		t.Fatalf("complete step3 failed: %v", err)
	}

	// 全部完成——可进 verifying。
	if _, err := svc.Transition(ctx, testActor(), c.ChangeID, "verifying", ""); err != nil {
		t.Fatalf("verifying must pass after all steps done: %v", err)
	}
}

func TestStepCompleteRequiresActive(t *testing.T) {
	svc, approvalSvc, _ := setupWithSteps(t)
	ctx := context.Background()
	c := createDraft(t, svc)
	defineTestSteps(t, svc, c.ChangeID)
	approveAndSchedule(t, svc, approvalSvc, c.ChangeID)
	// 非 releasing 状态操作步骤。
	if _, err := svc.CompleteStep(ctx, testActor(), c.ChangeID, 1); err == nil {
		t.Fatal("complete outside releasing must be rejected")
	}
	_, _ = svc.Transition(ctx, testActor(), c.ChangeID, "releasing", "")
	// pending 步（未激活）不能完成。
	if _, err := svc.CompleteStep(ctx, testActor(), c.ChangeID, 2); err == nil {
		t.Fatal("pending step complete must be rejected")
	}
}
