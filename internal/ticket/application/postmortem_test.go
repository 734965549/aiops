package application

import (
	"context"
	"strings"
	"testing"
)

func TestGeneratePostmortemHappyPath(t *testing.T) {
	repo := newMemRepo()
	audit := &memAudit{}
	svc := NewService(repo)
	svc.SetAuditRecorder(audit)
	ticket := createTestTicket(t, svc)
	ctx := context.Background()
	_, _ = svc.AddComment(ctx, testActor(), ticket.TicketID, "根因确认为连接池配置过小，已扩容")
	_ = svc.AddLink(ctx, testActor(), ticket.TicketID, "alert", "al-1")

	out := "## 事件经过\n数据库告警。\n## 根因分析\n连接池过小。\n## 处置过程\n扩容。\n## 改进措施\n- 增加池监控。"
	model := &fakeSummaryModel{available: true, out: out}
	pm, err := svc.GeneratePostmortem(ctx, testActor(), ticket.TicketID, model)
	if err != nil {
		t.Fatalf("postmortem failed: %v", err)
	}
	if !strings.Contains(pm, "## 根因分析") {
		t.Fatalf("postmortem must pass through model output: %q", pm)
	}
	if !strings.Contains(model.lastUser, "连接池配置过小") || !strings.Contains(model.lastUser, "alert/al-1") {
		t.Fatalf("prompt must carry comment/link facts: %q", model.lastUser)
	}
	found := false
	for _, e := range audit.entries {
		if e.Action == "ai_postmortem" {
			found = true
			if _, ok := e.Payload["postmortem"]; ok {
				t.Fatal("audit must not embed model output")
			}
			if _, ok := e.Payload["input_truncated"]; !ok {
				t.Fatal("audit must record input_truncated flag")
			}
		}
	}
	if !found {
		t.Fatal("ai_postmortem audit missing")
	}
}

func TestGeneratePostmortemNoModelFails(t *testing.T) {
	svc := NewService(newMemRepo())
	ticket := createTestTicket(t, svc)
	if _, err := svc.GeneratePostmortem(context.Background(), testActor(), ticket.TicketID, nil); err == nil {
		t.Fatal("nil model must fail")
	}
	model := &fakeSummaryModel{available: false}
	if _, err := svc.GeneratePostmortem(context.Background(), testActor(), ticket.TicketID, model); err == nil {
		t.Fatal("unavailable model must fail")
	}
}

func TestGeneratePostmortemEmptyOutputRejected(t *testing.T) {
	svc := NewService(newMemRepo())
	ticket := createTestTicket(t, svc)
	model := &fakeSummaryModel{available: true, out: "  \n "}
	if _, err := svc.GeneratePostmortem(context.Background(), testActor(), ticket.TicketID, model); err == nil {
		t.Fatal("empty model output must be rejected")
	}
}

func TestGeneratePostmortemInputTruncationMarked(t *testing.T) {
	repo := newMemRepo()
	svc := NewService(repo)
	ticket := createTestTicket(t, svc)
	ctx := context.Background()
	// 写入 35 条评论触发条数截断。
	for i := 0; i < 35; i++ {
		_, _ = svc.AddComment(ctx, testActor(), ticket.TicketID, "进展更新")
	}
	model := &fakeSummaryModel{available: true, out: "## 事件经过\nx"}
	if _, err := svc.GeneratePostmortem(ctx, testActor(), ticket.TicketID, model); err != nil {
		t.Fatalf("postmortem failed: %v", err)
	}
	if !strings.Contains(model.lastUser, "输入已按规模截断") {
		t.Fatal("truncation must be honestly marked in prompt input")
	}
	// 截断后仅保留最近 30 条：第一条早期评论的时间线计数可近似校验——
	// 输入中评论行数应不超过 30。
	lines := strings.Count(model.lastUser, "- [")
	if lines > postmortemMaxComments {
		t.Fatalf("prompt must cap comments at %d, got %d", postmortemMaxComments, lines)
	}
}
