package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/execution/domain"
)

// 批次 L5h（AI 开放 execution.tasks.propose）：AI 会话来源任务永不绕过人工确认。
// 低风险任务对 manual 来源直达 pending_execute；ai_conversation 来源即使低风险也必须落 pending_confirm——
// 模型（或模型诱导的 UI 动作）创建的任务只能是"待确认"，真实执行始终要人输入 CONFIRM。

func TestAISourceNeverSkipsConfirmation(t *testing.T) {
	for _, tc := range []struct {
		source string
		risk   string
		want   domain.TaskStatus
	}{
		{"manual", "low", domain.StatusPendingExecute},
		{"ai_conversation", "low", domain.StatusPendingConfirm},
		{"ai_conversation", "medium", domain.StatusPendingConfirm},
	} {
		tasks := newFakeTaskRepo()
		svc := newApprovalGateSvc(tasks, newFakeStepRepo(), &capturingExecAudit{})
		in := lowRiskScriptInput(tc.risk)
		in.SourceType = tc.source
		created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, in)
		if err != nil {
			t.Fatalf("%s/%s: %v", tc.source, tc.risk, err)
		}
		if created.Status != string(tc.want) {
			t.Fatalf("%s/%s must land %s, got %s", tc.source, tc.risk, tc.want, created.Status)
		}
		if tc.want == domain.StatusPendingConfirm && created.ConfirmURL == "" {
			t.Fatalf("%s/%s pending_confirm must carry confirm_url", tc.source, tc.risk)
		}
	}
}

func TestAISourceHighRiskStillGoesThroughApproval(t *testing.T) {
	tasks := newFakeTaskRepo()
	svc := newApprovalGateSvc(tasks, newFakeStepRepo(), &capturingExecAudit{})
	svc.SetApprovalSubmitter(&fakeApprovalSubmitter{})
	in := manualTaskInput("high")
	in.SourceType = "ai_conversation"
	created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, in)
	if err != nil {
		t.Fatal(err)
	}
	if created.Status != string(domain.StatusPendingApproval) || created.ApprovalID == "" {
		t.Fatalf("AI high risk must enter approval gate, got %s/%q", created.Status, created.ApprovalID)
	}
}

// lowRiskScriptInput 非 prod 的 script 操作默认低风险（DefaultRiskForOperation），medium 经显式覆盖抬升。
func lowRiskScriptInput(risk string) CreateTaskInput {
	return CreateTaskInput{
		SourceType: "manual", Name: "低风险脚本", OperationType: "script",
		TargetType: "host", TargetID: "h1", TargetName: "node-1",
		Environment: "dev", RiskLevel: risk,
	}
}
