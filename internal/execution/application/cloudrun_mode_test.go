package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/execution/domain"
)

// cloudrun 介体的 runbook 展开应派生 adapter 模式（批次 9 创建链关键接缝）——
// 漏掉则 adapter 任务永不被 worker 拾取。
func TestCreateRunbookTaskOnCloudRunMediumDerivesAdapterMode(t *testing.T) {
	media, specs := agentRunbookFixture()
	media.media = append(media.media, domain.ExecutionMedium{
		MediumID: "med-cloud-1", MediumType: domain.MediumCloudRunCmd, Environment: "prod",
		Region: "cn-north-4", IntegrationAccountID: "acc-1",
		Capabilities: []string{"shell"}, Enabled: true,
		HealthStatus: domain.MediumHealthOnline, MaxRiskLevel: domain.RiskHigh,
	})
	specs.specs["spec-cloud"] = &domain.CommandSpec{
		CommandSpecID: "spec-cloud", Name: "云检查", MediumTypes: []string{"cloud_run_command"},
		RiskLevel: domain.RiskLow, Enabled: true, TimeoutSeconds: 60,
		CommandTemplate: "echo {msg}", ArgumentSchema: map[string]any{},
	}
	tpl := &ExecutableRunbook{
		TemplateID: "tpl-cloud", Name: "云演练", OperationType: "runbook", RiskLevel: "low",
		Steps: []ExecutableRunbookStep{
			{
				StepID: "s1", StepOrder: 1, Name: "云步骤", ActionType: "command", RiskLevel: "low",
				CommandSpecID:     "spec-cloud",
				DefaultParameters: map[string]any{"msg": "hi"},
				MediumSelector:    RunbookMediumSelector{MediumType: "cloud_run_command", Environment: "prod"},
			},
		},
	}
	svc, taskRepo, _ := newAgentRunbookService(media, specs, tpl)

	created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTaskInput{
		SourceType: "alert", SourceID: "a1", RunbookTemplateID: "tpl-cloud", ExecutionMode: "agent",
	})
	if err != nil {
		t.Fatal(err)
	}
	task := taskRepo.byID[created.TaskID]
	if task.ExecutionMode != domain.ModeAdapter {
		t.Fatalf("expected adapter mode for cloudrun medium, got %s", task.ExecutionMode)
	}
	// cloudrun 介体风险下限 high（契约 §5）——初始 pending_confirm、dispatch 为空；
	// 确认后 dispatch 必须转 pending 才能被 worker 拾取（确认门覆盖 adapter 的钉扎）。
	if task.Status != domain.StatusPendingConfirm {
		t.Fatalf("expected pending_confirm for high-risk-floor medium, got %s", task.Status)
	}
	if task.DispatchStatus != "" {
		t.Fatalf("pre-confirm dispatch must be empty, got %s", task.DispatchStatus)
	}
	if _, err := svc.Confirm(context.Background(), created.TaskID, Actor{UserID: "u1"}, ConfirmTaskInput{Confirm: true, ConfirmText: "CONFIRM"}); err != nil {
		t.Fatal(err)
	}
	confirmed := taskRepo.byID[created.TaskID]
	if confirmed.DispatchStatus != domain.DispatchPending {
		t.Fatalf("post-confirm dispatch must be pending for adapter pickup, got %s", confirmed.DispatchStatus)
	}
}

func TestExecutionModeForMediumMapping(t *testing.T) {
	// 批次 11/12 语义更新：kubernetes_pod/database_readonly 同 cloud_run_command 派生 adapter（平台直连）。
	for _, mt := range []domain.MediumType{domain.MediumCloudRunCmd, domain.MediumK8sPod, domain.MediumDBReadonly} {
		if domain.ExecutionModeForMedium(mt) != domain.ModeAdapter {
			t.Fatalf("%s must derive adapter mode", mt)
		}
	}
	for _, mt := range []domain.MediumType{domain.MediumJumpbox, domain.MediumTargetHost} {
		if domain.ExecutionModeForMedium(mt) != domain.ModeAgent {
			t.Fatalf("%s must derive agent mode", mt)
		}
	}
}
