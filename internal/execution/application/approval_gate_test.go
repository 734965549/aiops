package application

import (
	"context"
	"errors"
	"testing"
	"time"

	approvalapp "github.com/734965549/aiops/internal/approval/application"
	approvaldomain "github.com/734965549/aiops/internal/approval/domain"
	"github.com/734965549/aiops/internal/execution/domain"
)

// fakeApprovalSubmitter 审批提交端口内存实现——记录提交输入并按配置返回。
type fakeApprovalSubmitter struct {
	submissions []approvalapp.SubmitInput
	err         error
	nextID      int
}

func (f *fakeApprovalSubmitter) Submit(_ context.Context, _ approvalapp.Actor, in approvalapp.SubmitInput) (*approvaldomain.Request, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.submissions = append(f.submissions, in)
	f.nextID++
	return &approvaldomain.Request{
		ApprovalID: "appr-fake" + string(rune('0'+f.nextID)),
		ObjectType: approvaldomain.ObjectExecution,
		ObjectID:   in.ObjectID,
		Title:      in.Title,
		Status:     approvaldomain.StatusPending,
	}, nil
}

func newApprovalGateSvc(tasks *fakeTaskRepo, steps *fakeStepRepo, audit *capturingExecAudit) *TaskService {
	svc := NewTaskService(tasks, steps, &fakeTaskCreator{tasks: tasks, steps: steps}, nil, nil, audit, nil, nil, nil)
	svc.now = func() time.Time { return time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC) }
	return svc
}

func manualTaskInput(risk string) CreateTaskInput {
	return CreateTaskInput{
		SourceType: "manual", Name: "高危命令执行", OperationType: "command",
		TargetType: "host", TargetID: "h1", TargetName: "node-1",
		Environment: "prod", RiskLevel: risk,
		CommandSpecID: "cmd_disk_check",
	}
}

// TestApprovalGate_HighRiskAutoSubmits 高风险创建自动提交审批——pending_approval 全封闭。
func TestApprovalGate_HighRiskAutoSubmits(t *testing.T) {
	tasks := newFakeTaskRepo()
	steps := newFakeStepRepo()
	audit := &capturingExecAudit{}
	svc := newApprovalGateSvc(tasks, steps, audit)
	submitter := &fakeApprovalSubmitter{}
	svc.SetApprovalSubmitter(submitter)

	created, err := svc.Create(context.Background(), Actor{UserID: "u-creator"}, manualTaskInput("high"))
	if err != nil {
		t.Fatal(err)
	}
	if created.Status != string(domain.StatusPendingApproval) {
		t.Fatalf("expected pending_approval, got %s", created.Status)
	}
	if created.ApprovalID == "" {
		t.Fatal("expected approval_id in result")
	}
	if created.ConfirmURL != "" {
		t.Fatalf("pending_approval must not carry confirm_url, got %s", created.ConfirmURL)
	}
	if len(submitter.submissions) != 1 {
		t.Fatalf("expected 1 submission, got %d", len(submitter.submissions))
	}
	sub := submitter.submissions[0]
	if sub.ObjectType != "execution" || sub.ObjectID != created.TaskID {
		t.Fatalf("submission object mismatch: %+v", sub)
	}
	if sub.RiskLevel != "high" {
		t.Fatalf("risk_level: %s", sub.RiskLevel)
	}
	if len(sub.ApproverIDs) != 0 {
		t.Fatalf("expected open approval (no approver_ids), got %v", sub.ApproverIDs)
	}
	// 落库状态核对
	task, err := tasks.GetByID(context.Background(), created.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != domain.StatusPendingApproval || task.ApprovalID != created.ApprovalID {
		t.Fatalf("persisted task mismatch: status=%s approval=%s", task.Status, task.ApprovalID)
	}
	// 审计：创建 + 审批提交各一条
	foundSubmit := false
	for _, rec := range audit.rows {
		if rec.Action == AuditApprovalSubmitted {
			foundSubmit = true
		}
	}
	if !foundSubmit {
		t.Fatal("expected approval_submitted audit record")
	}
	// 全封闭：确认/执行在审批前一律拒绝
	if _, err := svc.Confirm(context.Background(), created.TaskID, Actor{UserID: "u-creator"}, ConfirmTaskInput{
		Confirm: true, ConfirmText: "CONFIRM",
	}); err == nil {
		t.Fatal("confirm must fail while pending_approval")
	}
}

// TestApprovalGate_ChangeSourceExempt change 来源豁免——不重复审批，走既有 pending_confirm。
func TestApprovalGate_ChangeSourceExempt(t *testing.T) {
	tasks := newFakeTaskRepo()
	steps := newFakeStepRepo()
	svc := newApprovalGateSvc(tasks, steps, &capturingExecAudit{})
	submitter := &fakeApprovalSubmitter{}
	svc.SetApprovalSubmitter(submitter)

	in := manualTaskInput("critical")
	in.SourceType = "change"
	created, err := svc.Create(context.Background(), Actor{UserID: "u-ops"}, in)
	if err != nil {
		t.Fatal(err)
	}
	if created.Status != string(domain.StatusPendingConfirm) {
		t.Fatalf("change-source high risk must be pending_confirm, got %s", created.Status)
	}
	if len(submitter.submissions) != 0 {
		t.Fatalf("change-source must not submit approval, got %d submissions", len(submitter.submissions))
	}
}

// TestApprovalGate_MediumRiskNoApproval medium 风险不走审批——既有确认路径不变。
func TestApprovalGate_MediumRiskNoApproval(t *testing.T) {
	tasks := newFakeTaskRepo()
	steps := newFakeStepRepo()
	svc := newApprovalGateSvc(tasks, steps, &capturingExecAudit{})
	submitter := &fakeApprovalSubmitter{}
	svc.SetApprovalSubmitter(submitter)

	created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, manualTaskInput("medium"))
	if err != nil {
		t.Fatal(err)
	}
	if created.Status != string(domain.StatusPendingConfirm) || created.ApprovalID != "" {
		t.Fatalf("medium risk must be pending_confirm without approval, got %s/%s", created.Status, created.ApprovalID)
	}
	if len(submitter.submissions) != 0 {
		t.Fatal("medium risk must not submit approval")
	}
}

// TestApprovalGate_SubmitFailureCreatesNothing 审批提交失败——创建整体失败，任务不落库。
func TestApprovalGate_SubmitFailureCreatesNothing(t *testing.T) {
	tasks := newFakeTaskRepo()
	steps := newFakeStepRepo()
	svc := newApprovalGateSvc(tasks, steps, &capturingExecAudit{})
	submitter := &fakeApprovalSubmitter{err: errors.New("approval engine down")}
	svc.SetApprovalSubmitter(submitter)

	created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, manualTaskInput("high"))
	if err == nil {
		t.Fatal("expected error when approval submission fails")
	}
	if created != nil {
		t.Fatal("no result on failure")
	}
	if len(tasks.byID) != 0 {
		t.Fatalf("no task may persist on submission failure, got %d", len(tasks.byID))
	}
}

// TestApprovalGate_NilSubmitterFallsBack 引擎未接线时（单测零装配）回落既有语义——
// high 风险仍是 pending_confirm；生产装配恒接线，此为防御性登记行为。
func TestApprovalGate_NilSubmitterFallsBack(t *testing.T) {
	tasks := newFakeTaskRepo()
	steps := newFakeStepRepo()
	svc := newApprovalGateSvc(tasks, steps, &capturingExecAudit{})

	created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, manualTaskInput("high"))
	if err != nil {
		t.Fatal(err)
	}
	if created.Status != string(domain.StatusPendingConfirm) {
		t.Fatalf("nil submitter must fall back to pending_confirm, got %s", created.Status)
	}
}

// TestApprovalListener_ApprovedAdvancesToConfirm 审批通过回推 pending_confirm（仍须 CONFIRM）。
func TestApprovalListener_ApprovedAdvancesToConfirm(t *testing.T) {
	tasks := newFakeTaskRepo()
	steps := newFakeStepRepo()
	svc := newApprovalGateSvc(tasks, steps, &capturingExecAudit{})
	svc.SetApprovalSubmitter(&fakeApprovalSubmitter{})

	created, err := svc.Create(context.Background(), Actor{UserID: "u-creator"}, manualTaskInput("critical"))
	if err != nil {
		t.Fatal(err)
	}
	err = svc.OnApprovalDecided(context.Background(), &approvaldomain.Request{
		ApprovalID: created.ApprovalID, ObjectType: approvaldomain.ObjectExecution,
		ObjectID: created.TaskID, Status: approvaldomain.StatusApproved, DecidedBy: "u-approver",
	})
	if err != nil {
		t.Fatal(err)
	}
	task, _ := tasks.GetByID(context.Background(), created.TaskID)
	if task.Status != domain.StatusPendingConfirm {
		t.Fatalf("approved must advance to pending_confirm, got %s", task.Status)
	}
	// 推进后 CONFIRM 路径可用——审批不替代确认
	if _, err := svc.Confirm(context.Background(), created.TaskID, Actor{UserID: "u-creator"}, ConfirmTaskInput{
		Confirm: true, ConfirmText: "CONFIRM",
	}); err != nil {
		t.Fatalf("confirm after approval must succeed: %v", err)
	}
}

// TestApprovalListener_RejectedCancelsTask 审批拒绝回推 cancelled 终态。
func TestApprovalListener_RejectedCancelsTask(t *testing.T) {
	tasks := newFakeTaskRepo()
	steps := newFakeStepRepo()
	audit := &capturingExecAudit{}
	svc := newApprovalGateSvc(tasks, steps, audit)
	svc.SetApprovalSubmitter(&fakeApprovalSubmitter{})

	created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, manualTaskInput("high"))
	if err != nil {
		t.Fatal(err)
	}
	err = svc.OnApprovalDecided(context.Background(), &approvaldomain.Request{
		ApprovalID: created.ApprovalID, ObjectType: approvaldomain.ObjectExecution,
		ObjectID: created.TaskID, Status: approvaldomain.StatusRejected,
		DecidedBy: "u-approver", DecisionComment: "风险不可接受",
	})
	if err != nil {
		t.Fatal(err)
	}
	task, _ := tasks.GetByID(context.Background(), created.TaskID)
	if task.Status != domain.StatusCancelled {
		t.Fatalf("rejected must cancel task, got %s", task.Status)
	}
	if task.FinishedAt == nil {
		t.Fatal("cancelled task must carry finished_at")
	}
	foundAudit := false
	for _, rec := range audit.rows {
		if rec.Action == AuditApprovalRejected {
			foundAudit = true
		}
	}
	if !foundAudit {
		t.Fatal("expected approval_rejected audit")
	}
}

// TestApprovalListener_WithdrawalCancelsTask 申请人撤回审批——任务同步取消（全封闭唯一出口之二）。
func TestApprovalListener_WithdrawalCancelsTask(t *testing.T) {
	tasks := newFakeTaskRepo()
	steps := newFakeStepRepo()
	svc := newApprovalGateSvc(tasks, steps, &capturingExecAudit{})
	svc.SetApprovalSubmitter(&fakeApprovalSubmitter{})

	created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, manualTaskInput("high"))
	if err != nil {
		t.Fatal(err)
	}
	err = svc.OnApprovalDecided(context.Background(), &approvaldomain.Request{
		ApprovalID: created.ApprovalID, ObjectType: approvaldomain.ObjectExecution,
		ObjectID: created.TaskID, Status: approvaldomain.StatusCancelled, DecidedBy: "u1",
	})
	if err != nil {
		t.Fatal(err)
	}
	task, _ := tasks.GetByID(context.Background(), created.TaskID)
	if task.Status != domain.StatusCancelled {
		t.Fatalf("withdrawal must cancel task, got %s", task.Status)
	}
}

// TestApprovalListener_StaleEventIgnored 陈旧事件防护——状态已推进或审批单 ID 不匹配时 no-op。
func TestApprovalListener_StaleEventIgnored(t *testing.T) {
	tasks := newFakeTaskRepo()
	steps := newFakeStepRepo()
	svc := newApprovalGateSvc(tasks, steps, &capturingExecAudit{})
	svc.SetApprovalSubmitter(&fakeApprovalSubmitter{})

	created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, manualTaskInput("high"))
	if err != nil {
		t.Fatal(err)
	}
	// 审批单 ID 不匹配
	err = svc.OnApprovalDecided(context.Background(), &approvaldomain.Request{
		ApprovalID: "appr-other", ObjectType: approvaldomain.ObjectExecution,
		ObjectID: created.TaskID, Status: approvaldomain.StatusApproved, DecidedBy: "u-x",
	})
	if err != nil {
		t.Fatal(err)
	}
	task, _ := tasks.GetByID(context.Background(), created.TaskID)
	if task.Status != domain.StatusPendingApproval {
		t.Fatalf("mismatched approval id must be ignored, got %s", task.Status)
	}
	// 正常推进后重复事件幂等
	_ = svc.OnApprovalDecided(context.Background(), &approvaldomain.Request{
		ApprovalID: created.ApprovalID, ObjectType: approvaldomain.ObjectExecution,
		ObjectID: created.TaskID, Status: approvaldomain.StatusApproved, DecidedBy: "u-x",
	})
	_ = svc.OnApprovalDecided(context.Background(), &approvaldomain.Request{
		ApprovalID: created.ApprovalID, ObjectType: approvaldomain.ObjectExecution,
		ObjectID: created.TaskID, Status: approvaldomain.StatusRejected, DecidedBy: "u-y",
	})
	task, _ = tasks.GetByID(context.Background(), created.TaskID)
	if task.Status != domain.StatusPendingConfirm {
		t.Fatalf("late rejection after approval must be ignored, got %s", task.Status)
	}
	// 非 execution 对象 no-op
	if err := svc.OnApprovalDecided(context.Background(), &approvaldomain.Request{
		ApprovalID: "appr-c1", ObjectType: approvaldomain.ObjectChange,
		ObjectID: created.TaskID, Status: approvaldomain.StatusApproved,
	}); err != nil {
		t.Fatal(err)
	}
}
