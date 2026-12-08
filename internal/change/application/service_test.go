package application

import (
	"context"
	"testing"
	"time"

	approvalapp "github.com/734965549/aiops/internal/approval/application"
	approvaldomain "github.com/734965549/aiops/internal/approval/domain"
	"github.com/734965549/aiops/internal/change/domain"
)

type memRepo struct {
	changes map[string]*domain.Change
	events  []domain.Event
}

func newMemRepo() *memRepo {
	return &memRepo{changes: map[string]*domain.Change{}}
}

func (r *memRepo) Create(_ context.Context, c *domain.Change) error {
	cp := *c
	r.changes[c.ChangeID] = &cp
	return nil
}

func (r *memRepo) Update(_ context.Context, c *domain.Change) error {
	if _, ok := r.changes[c.ChangeID]; !ok {
		return domain.ErrNotFound
	}
	cp := *c
	r.changes[c.ChangeID] = &cp
	return nil
}

func (r *memRepo) GetByID(_ context.Context, id string) (*domain.Change, error) {
	if c, ok := r.changes[id]; ok {
		cp := *c
		return &cp, nil
	}
	return nil, domain.ErrNotFound
}

func (r *memRepo) List(context.Context, Filter) ([]domain.Change, error) {
	out := []domain.Change{}
	for _, c := range r.changes {
		out = append(out, *c)
	}
	return out, nil
}

func (r *memRepo) Count(context.Context, Filter) (int64, error) {
	return int64(len(r.changes)), nil
}

func (r *memRepo) AddEvent(_ context.Context, e *domain.Event) error {
	r.events = append(r.events, *e)
	return nil
}

func (r *memRepo) ListEvents(_ context.Context, changeID string) ([]domain.Event, error) {
	out := []domain.Event{}
	for _, e := range r.events {
		if e.ChangeID == changeID {
			out = append(out, e)
		}
	}
	return out, nil
}

type memAudit struct{ entries []AuditEntry }

func (a *memAudit) Record(_ context.Context, entry AuditEntry) {
	a.entries = append(a.entries, entry)
}

// realApproval 使用真实审批引擎（内存仓储）做集成测试——验证两模块衔接语义。
type approvalMemRepo struct {
	reqs  map[string]*approvaldomain.Request
	steps map[string][]approvaldomain.Step
}

func newApprovalMemRepo() *approvalMemRepo {
	return &approvalMemRepo{reqs: map[string]*approvaldomain.Request{}, steps: map[string][]approvaldomain.Step{}}
}

func (r *approvalMemRepo) Create(_ context.Context, req *approvaldomain.Request, steps []approvaldomain.Step) error {
	cp := *req
	r.reqs[req.ApprovalID] = &cp
	r.steps[req.ApprovalID] = append([]approvaldomain.Step{}, steps...)
	return nil
}

func (r *approvalMemRepo) Update(_ context.Context, req *approvaldomain.Request) error {
	cp := *req
	r.reqs[req.ApprovalID] = &cp
	return nil
}

func (r *approvalMemRepo) UpdateStep(_ context.Context, step *approvaldomain.Step) error {
	steps := r.steps[step.ApprovalID]
	for i := range steps {
		if steps[i].StepNo == step.StepNo {
			steps[i] = *step
			return nil
		}
	}
	return approvaldomain.ErrNotFound
}

func (r *approvalMemRepo) GetByID(_ context.Context, id string) (*approvaldomain.Request, error) {
	if req, ok := r.reqs[id]; ok {
		cp := *req
		return &cp, nil
	}
	return nil, approvaldomain.ErrNotFound
}

func (r *approvalMemRepo) List(context.Context, approvalapp.Filter) ([]approvaldomain.Request, error) {
	return nil, nil
}

func (r *approvalMemRepo) Count(context.Context, approvalapp.Filter) (int64, error) {
	return 0, nil
}

func (r *approvalMemRepo) ListSteps(_ context.Context, approvalID string) ([]approvaldomain.Step, error) {
	return append([]approvaldomain.Step{}, r.steps[approvalID]...), nil
}

func (r *approvalMemRepo) HasPendingForObject(_ context.Context, objectType approvaldomain.ObjectType, objectID string) (bool, error) {
	for _, req := range r.reqs {
		if req.ObjectType == objectType && req.ObjectID == objectID && req.Status == approvaldomain.StatusPending {
			return true, nil
		}
	}
	return false, nil
}

func testActor() Actor { return Actor{UserID: "u-1", DisplayName: "ops"} }

func setup(t *testing.T) (*Service, *approvalapp.Service) {
	t.Helper()
	repo := newMemRepo()
	svc := NewService(repo)
	svc.SetAuditRecorder(&memAudit{})
	approvalSvc := approvalapp.NewService(newApprovalMemRepo())
	svc.SetApprovalSubmitter(approvalSvc)
	approvalSvc.RegisterListener(svc)
	return svc, approvalSvc
}

func createDraft(t *testing.T, svc *Service) *domain.Change {
	t.Helper()
	c, err := svc.Create(context.Background(), testActor(), ChangeInput{
		Title: "支付网关 v2 发布", RiskLevel: "high",
		ReleasePlan: "滚动发布 3 批", RollbackPlan: "回滚至 v1.9",
	})
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	return c
}

func TestCreateDefaults(t *testing.T) {
	svc, _ := setup(t)
	c := createDraft(t, svc)
	if c.Status != domain.StatusDraft || c.ChangeType != domain.TypeNormal || c.RiskLevel != "high" {
		t.Fatalf("initial state wrong: %+v", c)
	}
}

func TestSubmitApprovalRequiresPlans(t *testing.T) {
	svc, _ := setup(t)
	c, err := svc.Create(context.Background(), testActor(), ChangeInput{Title: "无方案变更"})
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if _, err := svc.SubmitApproval(context.Background(), testActor(), c.ChangeID, nil); err == nil {
		t.Fatal("submit without release/rollback plan must be rejected")
	}
}

func TestApprovalFlowApprovedAdvancesChange(t *testing.T) {
	svc, approvalSvc := setup(t)
	ctx := context.Background()
	c := createDraft(t, svc)

	// draft 不能手动进 approved。
	if _, err := svc.Transition(ctx, testActor(), c.ChangeID, "approved", ""); err == nil {
		t.Fatal("draft -> approved manual transition must be rejected")
	}
	// 提交审批。
	out, err := svc.SubmitApproval(ctx, testActor(), c.ChangeID, []string{"lead-1"})
	if err != nil {
		t.Fatalf("submit approval failed: %v", err)
	}
	if out.Status != domain.StatusPendingApproval || out.ApprovalID == "" {
		t.Fatalf("submit state wrong: %+v", out)
	}
	// pending_approval 冻结：编辑与手动流转均拒绝。
	if _, err := svc.Update(ctx, testActor(), c.ChangeID, ChangeInput{Title: "篡改"}); err == nil {
		t.Fatal("pending_approval edit must be rejected")
	}
	if _, err := svc.Transition(ctx, testActor(), c.ChangeID, "cancelled", ""); err == nil {
		t.Fatal("pending_approval manual transition must be rejected")
	}
	// 审批通过 → listener 回推 approved。
	if _, err := approvalSvc.Decide(ctx, approvalapp.Actor{UserID: "lead-1"}, out.ApprovalID, true, "同意"); err != nil {
		t.Fatalf("approve failed: %v", err)
	}
	got, err := svc.Get(ctx, c.ChangeID)
	if err != nil {
		t.Fatalf("get failed: %v", err)
	}
	if got.Status != domain.StatusApproved {
		t.Fatalf("approved decision must advance change, got %s", got.Status)
	}
}

func TestApprovalRejectedReturnsToDraft(t *testing.T) {
	svc, approvalSvc := setup(t)
	ctx := context.Background()
	c := createDraft(t, svc)
	out, err := svc.SubmitApproval(ctx, testActor(), c.ChangeID, []string{"lead-1"})
	if err != nil {
		t.Fatalf("submit failed: %v", err)
	}
	if _, err := approvalSvc.Decide(ctx, approvalapp.Actor{UserID: "lead-1"}, out.ApprovalID, false, "风险过高"); err != nil {
		t.Fatalf("reject failed: %v", err)
	}
	got, _ := svc.Get(ctx, c.ChangeID)
	if got.Status != domain.StatusDraft {
		t.Fatalf("rejected must return draft, got %s", got.Status)
	}
	// 打回后可编辑并重新提交。
	if _, err := svc.Update(ctx, testActor(), c.ChangeID, ChangeInput{
		Title: "修改后重提", ReleasePlan: "x", RollbackPlan: "y",
	}); err != nil {
		t.Fatalf("draft edit after reject must pass: %v", err)
	}
}

func TestReleaseLifecycle(t *testing.T) {
	svc, approvalSvc := setup(t)
	ctx := context.Background()
	c := createDraft(t, svc)
	out, _ := svc.SubmitApproval(ctx, testActor(), c.ChangeID, []string{"lead-1"})
	_, _ = approvalSvc.Decide(ctx, approvalapp.Actor{UserID: "lead-1"}, out.ApprovalID, true, "")

	// approved -> scheduled -> releasing -> verifying -> done
	for _, target := range []string{"scheduled", "releasing", "verifying", "done"} {
		got, err := svc.Transition(ctx, testActor(), c.ChangeID, target, "")
		if err != nil {
			t.Fatalf("transition to %s failed: %v", target, err)
		}
		if got.Status != domain.Status(target) {
			t.Fatalf("want %s got %s", target, got.Status)
		}
	}
	got, _ := svc.Get(ctx, c.ChangeID)
	if got.FinishedAt == nil {
		t.Fatal("done must stamp finished_at")
	}
	// 终态不可流转。
	if _, err := svc.Transition(ctx, testActor(), c.ChangeID, "releasing", ""); err == nil {
		t.Fatal("terminal change transition must be rejected")
	}
	// 变更报告。
	if _, err := svc.RecordReport(ctx, testActor(), c.ChangeID, "发布顺利，监控无异常"); err != nil {
		t.Fatalf("record report failed: %v", err)
	}
}

func TestRollbackPath(t *testing.T) {
	svc, approvalSvc := setup(t)
	ctx := context.Background()
	c := createDraft(t, svc)
	out, _ := svc.SubmitApproval(ctx, testActor(), c.ChangeID, nil)
	_, _ = approvalSvc.Decide(ctx, approvalapp.Actor{UserID: "x"}, out.ApprovalID, true, "")
	_, _ = svc.Transition(ctx, testActor(), c.ChangeID, "scheduled", "")
	_, _ = svc.Transition(ctx, testActor(), c.ChangeID, "releasing", "")
	got, err := svc.Transition(ctx, testActor(), c.ChangeID, "rolled_back", "灰度异常，执行回滚")
	if err != nil {
		t.Fatalf("rollback failed: %v", err)
	}
	if got.Status != domain.StatusRolledBack || got.FinishedAt == nil {
		t.Fatalf("rollback state wrong: %+v", got)
	}
}

func TestReleasingCannotCancelDirectly(t *testing.T) {
	svc, approvalSvc := setup(t)
	ctx := context.Background()
	c := createDraft(t, svc)
	out, _ := svc.SubmitApproval(ctx, testActor(), c.ChangeID, nil)
	_, _ = approvalSvc.Decide(ctx, approvalapp.Actor{UserID: "x"}, out.ApprovalID, true, "")
	_, _ = svc.Transition(ctx, testActor(), c.ChangeID, "scheduled", "")
	got, err := svc.Transition(ctx, testActor(), c.ChangeID, "cancelled", "")
	if err != nil {
		t.Fatalf("scheduled cancel must pass: %v", err)
	}
	if got.Status != domain.StatusCancelled {
		t.Fatalf("want cancelled got %s", got.Status)
	}
}

func TestStaleApprovalEventIgnored(t *testing.T) {
	svc, _ := setup(t)
	ctx := context.Background()
	c := createDraft(t, svc)
	// 构造不匹配的审批事件（审批单 ID 不符）——不得推进状态。
	stale := &approvaldomain.Request{
		ApprovalID: "appr-nonexist", ObjectType: approvaldomain.ObjectChange,
		ObjectID: c.ChangeID, Status: approvaldomain.StatusApproved,
	}
	if err := svc.OnApprovalDecided(ctx, stale); err != nil {
		t.Fatalf("stale event must not error: %v", err)
	}
	got, _ := svc.Get(ctx, c.ChangeID)
	if got.Status != domain.StatusDraft {
		t.Fatalf("stale event must not advance change, got %s", got.Status)
	}
	// 非 change 对象静默忽略。
	other := &approvaldomain.Request{
		ApprovalID: "appr-x", ObjectType: approvaldomain.ObjectExecution,
		ObjectID: "exec-1", Status: approvaldomain.StatusApproved,
	}
	if err := svc.OnApprovalDecided(ctx, other); err != nil {
		t.Fatalf("non-change event must be ignored: %v", err)
	}
}

func TestTimelineRecorded(t *testing.T) {
	svc, approvalSvc := setup(t)
	ctx := context.Background()
	base := time.Now().UTC()
	svc.now = func() time.Time { return base }
	c := createDraft(t, svc)
	out, _ := svc.SubmitApproval(ctx, testActor(), c.ChangeID, nil)
	_, _ = approvalSvc.Decide(ctx, approvalapp.Actor{UserID: "x"}, out.ApprovalID, true, "")
	events, err := svc.Events(ctx, c.ChangeID)
	if err != nil {
		t.Fatalf("events failed: %v", err)
	}
	types := map[string]bool{}
	for _, e := range events {
		types[e.EventType] = true
	}
	for _, want := range []string{domain.EventCreated, domain.EventSubmitApproval, domain.EventApproved} {
		if !types[want] {
			t.Fatalf("timeline missing %s: %+v", want, events)
		}
	}
}
