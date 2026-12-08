package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/approval/domain"
)

type memRepo struct {
	reqs  map[string]*domain.Request
	steps map[string][]domain.Step
}

func newMemRepo() *memRepo {
	return &memRepo{reqs: map[string]*domain.Request{}, steps: map[string][]domain.Step{}}
}

func (r *memRepo) Create(_ context.Context, req *domain.Request, steps []domain.Step) error {
	cp := *req
	r.reqs[req.ApprovalID] = &cp
	r.steps[req.ApprovalID] = append([]domain.Step{}, steps...)
	return nil
}

func (r *memRepo) Update(_ context.Context, req *domain.Request) error {
	if _, ok := r.reqs[req.ApprovalID]; !ok {
		return domain.ErrNotFound
	}
	cp := *req
	r.reqs[req.ApprovalID] = &cp
	return nil
}

func (r *memRepo) UpdateStep(_ context.Context, step *domain.Step) error {
	steps := r.steps[step.ApprovalID]
	for i := range steps {
		if steps[i].StepNo == step.StepNo {
			steps[i] = *step
			return nil
		}
	}
	return domain.ErrNotFound
}

func (r *memRepo) GetByID(_ context.Context, id string) (*domain.Request, error) {
	if req, ok := r.reqs[id]; ok {
		cp := *req
		return &cp, nil
	}
	return nil, domain.ErrNotFound
}

func (r *memRepo) List(context.Context, Filter) ([]domain.Request, error) {
	out := []domain.Request{}
	for _, req := range r.reqs {
		out = append(out, *req)
	}
	return out, nil
}

func (r *memRepo) Count(context.Context, Filter) (int64, error) {
	return int64(len(r.reqs)), nil
}

func (r *memRepo) ListSteps(_ context.Context, approvalID string) ([]domain.Step, error) {
	return append([]domain.Step{}, r.steps[approvalID]...), nil
}

func (r *memRepo) HasPendingForObject(_ context.Context, objectType domain.ObjectType, objectID string) (bool, error) {
	for _, req := range r.reqs {
		if req.ObjectType == objectType && req.ObjectID == objectID && req.Status == domain.StatusPending {
			return true, nil
		}
	}
	return false, nil
}

type memListener struct{ decided []*domain.Request }

func (l *memListener) OnApprovalDecided(_ context.Context, req *domain.Request) error {
	l.decided = append(l.decided, req)
	return nil
}

func testActor() Actor { return Actor{UserID: "u-1", DisplayName: "ops"} }

func submit(t *testing.T, svc *Service, risk string, approvers []string) *domain.Request {
	t.Helper()
	req, err := svc.Submit(context.Background(), testActor(), SubmitInput{
		ObjectType: "change", ObjectID: "chg-1", Title: "发布支付网关 v2",
		RiskLevel: risk, ApproverIDs: approvers,
	})
	if err != nil {
		t.Fatalf("submit failed: %v", err)
	}
	return req
}

func TestSubmitCreatesStepsByRisk(t *testing.T) {
	svc := NewService(newMemRepo())
	req := submit(t, svc, "critical", []string{"lead-1", "lead-2"})
	if len(req.Steps) != 2 {
		t.Fatalf("critical must have 2 steps, got %d", len(req.Steps))
	}
	req2, err := svc.Submit(context.Background(), testActor(), SubmitInput{
		ObjectType: "execution", ObjectID: "exec-1", Title: "x", RiskLevel: "medium",
	})
	if err != nil {
		t.Fatalf("submit failed: %v", err)
	}
	if len(req2.Steps) != 1 {
		t.Fatalf("medium must have 1 step, got %d", len(req2.Steps))
	}
}

func TestSubmitDuplicatePendingRejected(t *testing.T) {
	svc := NewService(newMemRepo())
	submit(t, svc, "medium", nil)
	_, err := svc.Submit(context.Background(), testActor(), SubmitInput{
		ObjectType: "change", ObjectID: "chg-1", Title: "dup",
	})
	if err == nil {
		t.Fatal("duplicate pending submit must be rejected")
	}
}

func TestDecideMultiStepChain(t *testing.T) {
	svc := NewService(newMemRepo())
	listener := &memListener{}
	svc.RegisterListener(listener)
	req := submit(t, svc, "critical", []string{"lead-1", "lead-2"})
	ctx := context.Background()

	// 非指定审批人拒绝。
	if _, err := svc.Decide(ctx, Actor{UserID: "other"}, req.ApprovalID, true, ""); err == nil {
		t.Fatal("non-approver decide must be rejected")
	}
	// 第一级通过：审批单仍 pending，步骤推进。
	out, err := svc.Decide(ctx, Actor{UserID: "lead-1"}, req.ApprovalID, true, "同意")
	if err != nil {
		t.Fatalf("step1 approve failed: %v", err)
	}
	if out.Status != domain.StatusPending || out.CurrentStep != 2 {
		t.Fatalf("after step1: status=%s step=%d", out.Status, out.CurrentStep)
	}
	if len(listener.decided) != 0 {
		t.Fatal("listener must not fire before final decision")
	}
	// 第二级通过：终态 approved，listener 触发。
	final, err := svc.Decide(ctx, Actor{UserID: "lead-2"}, req.ApprovalID, true, "同意")
	if err != nil {
		t.Fatalf("step2 approve failed: %v", err)
	}
	if final.Status != domain.StatusApproved || final.DecidedAt == nil {
		t.Fatalf("final state wrong: %+v", final)
	}
	if len(listener.decided) != 1 {
		t.Fatalf("listener must fire once, got %d", len(listener.decided))
	}
	// 终态不可再审批。
	if _, err := svc.Decide(ctx, Actor{UserID: "lead-2"}, req.ApprovalID, true, ""); err == nil {
		t.Fatal("decide on terminal approval must be rejected")
	}
}

func TestRejectIsTerminal(t *testing.T) {
	svc := NewService(newMemRepo())
	req := submit(t, svc, "critical", []string{"lead-1", "lead-2"})
	out, err := svc.Decide(context.Background(), Actor{UserID: "lead-1"}, req.ApprovalID, false, "风险过高")
	if err != nil {
		t.Fatalf("reject failed: %v", err)
	}
	if out.Status != domain.StatusRejected {
		t.Fatalf("reject must terminate: %s", out.Status)
	}
}

func TestCancelOnlyApplicant(t *testing.T) {
	svc := NewService(newMemRepo())
	req := submit(t, svc, "medium", nil)
	ctx := context.Background()
	if _, err := svc.Cancel(ctx, Actor{UserID: "other"}, req.ApprovalID); err == nil {
		t.Fatal("non-applicant cancel must be rejected")
	}
	out, err := svc.Cancel(ctx, testActor(), req.ApprovalID)
	if err != nil {
		t.Fatalf("cancel failed: %v", err)
	}
	if out.Status != domain.StatusCancelled {
		t.Fatalf("cancel state wrong: %s", out.Status)
	}
	// 撤回后同对象可重新提交。
	if _, err := svc.Submit(ctx, testActor(), SubmitInput{
		ObjectType: "change", ObjectID: "chg-1", Title: "resubmit",
	}); err != nil {
		t.Fatalf("resubmit after cancel must pass: %v", err)
	}
}
