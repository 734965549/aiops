package execution

import (
	"context"
	"testing"

	execdomain "github.com/734965549/aiops/internal/execution/domain"
	notifapp "github.com/734965549/aiops/internal/notification/application"
	"github.com/734965549/aiops/internal/notification/domain"
)

type fakeSender struct {
	cmds []notifapp.SendCommand
}

func (f *fakeSender) Send(_ context.Context, cmd notifapp.SendCommand) (*domain.Message, error) {
	f.cmds = append(f.cmds, cmd)
	return &domain.Message{Status: domain.MessageStatusSuccess}, nil
}

func TestFinishNotifierSendsPerTerminalStatus(t *testing.T) {
	sender := &fakeSender{}
	n := NewFinishNotifier(sender, "ch-1", "tpl-1")
	n.OnExecutionFinished(context.Background(), &execdomain.Task{
		ID: "task-1", Name: "restart pay", OperationType: execdomain.OperationType("restart"),
		Status: execdomain.TaskStatus("success"), RiskLevel: execdomain.RiskLevel("high"),
		Environment: "prod", TargetName: "pay-svc",
	})
	if len(sender.cmds) != 1 {
		t.Fatalf("expected 1 finish notification, got %d", len(sender.cmds))
	}
	cmd := sender.cmds[0]
	if cmd.SourceType != SourceTypeExecutionFinished || cmd.SourceID != "task-1" {
		t.Fatalf("unexpected source: %s/%s", cmd.SourceType, cmd.SourceID)
	}
	if cmd.Vars["status"] != "success" || cmd.Vars["task_name"] != "restart pay" {
		t.Fatalf("template vars missing task fields: %+v", cmd.Vars)
	}
}

func TestFinishNotifierSilentWhenUnbound(t *testing.T) {
	sender := &fakeSender{}
	n := NewFinishNotifier(sender, "", "")
	n.OnExecutionFinished(context.Background(), &execdomain.Task{ID: "task-1"})
	if len(sender.cmds) != 0 {
		t.Fatal("unbound notifier must stay silent")
	}
}
