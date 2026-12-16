package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/approval/domain"
)

func submitExecution(t *testing.T, svc *Service, applicantID string, approvers []string) *domain.Request {
	t.Helper()
	req, err := svc.Submit(context.Background(), Actor{UserID: applicantID}, SubmitInput{
		ObjectType: "execution", ObjectID: "exec-1", Title: "高风险执行任务：重启核心库",
		RiskLevel: "high", ApproverIDs: approvers,
	})
	if err != nil {
		t.Fatalf("submit failed: %v", err)
	}
	return req
}

// TestFourEyes_ExecutionApplicantCannotSelfApprove 批次 L5c 四眼守卫——
// execution 对象开放审批下申请人本人 Decide 必须拒绝（无守卫则审批门禁形同虚设）。
func TestFourEyes_ExecutionApplicantCannotSelfApprove(t *testing.T) {
	svc := NewService(newMemRepo())
	req := submitExecution(t, svc, "u-applicant", nil) // 开放审批
	ctx := context.Background()

	if _, err := svc.Decide(ctx, Actor{UserID: "u-applicant"}, req.ApprovalID, true, "自己批"); err == nil {
		t.Fatal("applicant self-approve must be rejected for execution objects")
	}
	// 拒绝路径同样被守卫
	if _, err := svc.Decide(ctx, Actor{UserID: "u-applicant"}, req.ApprovalID, false, "自己拒"); err == nil {
		t.Fatal("applicant self-reject must be rejected for execution objects")
	}
	// 审批单未被污染——仍 pending
	out, err := svc.Get(ctx, req.ApprovalID)
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != domain.StatusPending {
		t.Fatalf("guard must not mutate approval, got %s", out.Status)
	}
	// 他人审批正常放行
	if _, err := svc.Decide(ctx, Actor{UserID: "u-approver"}, req.ApprovalID, true, "同意"); err != nil {
		t.Fatalf("other approver must succeed: %v", err)
	}
}

// TestFourEyes_ExecutionDesignatedApproverIsApplicant 指定审批人恰为申请人——同样拒绝（守卫优先于指定语义）。
func TestFourEyes_ExecutionDesignatedApproverIsApplicant(t *testing.T) {
	svc := NewService(newMemRepo())
	req := submitExecution(t, svc, "u-applicant", []string{"u-applicant"})
	if _, err := svc.Decide(context.Background(), Actor{UserID: "u-applicant"}, req.ApprovalID, true, ""); err == nil {
		t.Fatal("designated approver who is the applicant must still be rejected")
	}
}

// TestFourEyes_ChangeObjectUnchanged change 对象行为不变（既有边界如实登记——全域推广待复评）。
func TestFourEyes_ChangeObjectUnchanged(t *testing.T) {
	svc := NewService(newMemRepo())
	req, err := svc.Submit(context.Background(), Actor{UserID: "u-applicant"}, SubmitInput{
		ObjectType: "change", ObjectID: "chg-9", Title: "变更单", RiskLevel: "high",
	})
	if err != nil {
		t.Fatal(err)
	}
	// 开放审批下 change 申请人仍可自审——既有行为，不做静默扩张。
	if _, err := svc.Decide(context.Background(), Actor{UserID: "u-applicant"}, req.ApprovalID, true, ""); err != nil {
		t.Fatalf("change object behavior must be unchanged: %v", err)
	}
}
