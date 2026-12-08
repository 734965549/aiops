package application

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type spyNotifier struct {
	cmds    []NotificationSendCommand
	failErr error
}

func (s *spyNotifier) SendNotification(_ context.Context, cmd NotificationSendCommand) error {
	if s.failErr != nil {
		return s.failErr
	}
	s.cmds = append(s.cmds, cmd)
	return nil
}

func newNotifyService() (*Service, *memRepo) {
	repo := newMemRepo()
	return NewService(repo), repo
}

func TestNotifyCreatedBindingEnabled(t *testing.T) {
	svc, _ := newNotifyService()
	spy := &spyNotifier{}
	svc.SetNotifier(spy, "ch-1", "tpl-1")
	actor := Actor{UserID: "u1", DisplayName: "张三"}
	ticket, err := svc.Create(context.Background(), actor, TicketInput{Title: "数据库连接池耗尽"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(spy.cmds) != 1 {
		t.Fatalf("expected 1 notification, got %d", len(spy.cmds))
	}
	cmd := spy.cmds[0]
	if cmd.ChannelID != "ch-1" || cmd.TemplateID != "tpl-1" {
		t.Fatalf("binding mismatch: %+v", cmd)
	}
	if cmd.SourceType != SourceTypeTicketCreated || cmd.SourceID != ticket.TicketID {
		t.Fatalf("source mismatch: %+v", cmd)
	}
	if cmd.Vars["actor"] != "张三" || cmd.Vars["title"] != "数据库连接池耗尽" {
		t.Fatalf("vars mismatch: %+v", cmd.Vars)
	}
	if cmd.Title == "" || cmd.Content == "" {
		t.Fatalf("title/content must be non-empty for template-less default format")
	}
}

func TestNotifySkippedWithoutBinding(t *testing.T) {
	svc, _ := newNotifyService()
	spy := &spyNotifier{}
	// 通道绑定为空——端口存在但全部事件静默跳过。
	svc.SetNotifier(spy, "", "")
	actor := Actor{UserID: "u1"}
	if _, err := svc.Create(context.Background(), actor, TicketInput{Title: "x"}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(spy.cmds) != 0 {
		t.Fatalf("expected no notification without channel binding, got %d", len(spy.cmds))
	}
}

func TestNotifySkippedWithoutPort(t *testing.T) {
	svc, _ := newNotifyService()
	// 未注入端口（nil）——用例主链路不受任何影响。
	actor := Actor{UserID: "u1"}
	if _, err := svc.Create(context.Background(), actor, TicketInput{Title: "x"}); err != nil {
		t.Fatalf("create: %v", err)
	}
}

func TestNotifyTransitionCapturesFromStatus(t *testing.T) {
	svc, _ := newNotifyService()
	spy := &spyNotifier{}
	svc.SetNotifier(spy, "ch-1", "")
	actor := Actor{UserID: "u1", DisplayName: "李四"}
	ticket, err := svc.Create(context.Background(), actor, TicketInput{Title: "x"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.Transition(context.Background(), actor, ticket.TicketID, "in_progress"); err != nil {
		t.Fatalf("transition: %v", err)
	}
	// create + transition 两条通知。
	if len(spy.cmds) != 2 {
		t.Fatalf("expected 2 notifications, got %d", len(spy.cmds))
	}
	cmd := spy.cmds[1]
	if cmd.SourceType != SourceTypeTicketTransitioned {
		t.Fatalf("source type mismatch: %s", cmd.SourceType)
	}
	if cmd.Vars["status"] != "in_progress" {
		t.Fatalf("vars status mismatch: %+v", cmd.Vars)
	}
	// 内容必须体现 open -> in_progress 的真实流转（回归：from 捕获前于变更）。
	want := "从 open 流转为 in_progress"
	if !strings.Contains(cmd.Content, want) {
		t.Fatalf("content should contain %q, got %q", want, cmd.Content)
	}
}

func TestNotifyAssigned(t *testing.T) {
	svc, _ := newNotifyService()
	spy := &spyNotifier{}
	svc.SetNotifier(spy, "ch-1", "")
	actor := Actor{UserID: "u1"}
	ticket, err := svc.Create(context.Background(), actor, TicketInput{Title: "x"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.Assign(context.Background(), actor, ticket.TicketID, "u2", "王五"); err != nil {
		t.Fatalf("assign: %v", err)
	}
	cmd := spy.cmds[len(spy.cmds)-1]
	if cmd.SourceType != SourceTypeTicketAssigned {
		t.Fatalf("source type mismatch: %s", cmd.SourceType)
	}
	if cmd.Vars["assignee_name"] != "王五" {
		t.Fatalf("vars assignee mismatch: %+v", cmd.Vars)
	}
}

func TestNotifyFailureDoesNotBreakMainFlow(t *testing.T) {
	svc, _ := newNotifyService()
	spy := &spyNotifier{failErr: errors.New("channel unreachable")}
	svc.SetNotifier(spy, "ch-1", "")
	actor := Actor{UserID: "u1"}
	// 发送失败不得影响工单创建主链路（best-effort 语义）。
	if _, err := svc.Create(context.Background(), actor, TicketInput{Title: "x"}); err != nil {
		t.Fatalf("create must succeed despite notify failure: %v", err)
	}
}

func TestTransitionAuditFromStatusAccurate(t *testing.T) {
	svc, repo := newNotifyService()
	aud := &spyAudit{}
	svc.SetAuditRecorder(aud)
	actor := Actor{UserID: "u1"}
	ticket, err := svc.Create(context.Background(), actor, TicketInput{Title: "x"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.Transition(context.Background(), actor, ticket.TicketID, "in_progress"); err != nil {
		t.Fatalf("transition: %v", err)
	}
	_ = repo
	var transitionEntry *AuditEntry
	for i := range aud.entries {
		if aud.entries[i].Action == "transition" {
			transitionEntry = &aud.entries[i]
		}
	}
	if transitionEntry == nil {
		t.Fatalf("missing transition audit entry")
	}
	if transitionEntry.Payload["from_status"] != "open" || transitionEntry.Payload["to_status"] != "in_progress" {
		t.Fatalf("audit from/to must differ accurately, got %+v", transitionEntry.Payload)
	}
}

type spyAudit struct {
	entries []AuditEntry
}

func (s *spyAudit) Record(_ context.Context, entry AuditEntry) {
	s.entries = append(s.entries, entry)
}
