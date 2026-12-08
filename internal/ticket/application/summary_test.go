package application

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeSummaryModel struct {
	available bool
	out       string
	err       error
	lastUser  string
}

func (f *fakeSummaryModel) Available() bool { return f.available }
func (f *fakeSummaryModel) CompleteAnalysis(_ context.Context, _, userPrompt string) (string, error) {
	f.lastUser = userPrompt
	return f.out, f.err
}

func TestGenerateSummaryHappyPath(t *testing.T) {
	repo := newMemRepo()
	audit := &memAudit{}
	svc := NewService(repo)
	svc.SetAuditRecorder(audit)
	ticket := createTestTicket(t, svc)
	ctx := context.Background()
	_, _ = svc.AddComment(ctx, testActor(), ticket.TicketID, "已定位为连接池耗尽")
	_ = svc.AddLink(ctx, testActor(), ticket.TicketID, "alert", "al-1")

	model := &fakeSummaryModel{available: true, out: "问题概述：数据库缓慢。\n进展：已定位连接池耗尽。\n"}
	summary, err := svc.GenerateSummary(ctx, testActor(), ticket.TicketID, model)
	if err != nil {
		t.Fatalf("summary failed: %v", err)
	}
	if !strings.Contains(summary, "连接池耗尽") {
		t.Fatalf("summary should pass through model output: %q", summary)
	}
	// 输入包含评论与关联事实。
	if !strings.Contains(model.lastUser, "连接池耗尽") || !strings.Contains(model.lastUser, "alert/al-1") {
		t.Fatalf("prompt must carry comment/link facts: %q", model.lastUser)
	}
	// 审计动作记录且不含输出全文。
	found := false
	for _, e := range audit.entries {
		if e.Action == "ai_summary" {
			found = true
			if _, ok := e.Payload["summary"]; ok {
				t.Fatal("audit must not embed model output")
			}
		}
	}
	if !found {
		t.Fatal("ai_summary audit missing")
	}
}

func TestGenerateSummaryNoModel503(t *testing.T) {
	svc := NewService(newMemRepo())
	ticket := createTestTicket(t, svc)
	if _, err := svc.GenerateSummary(context.Background(), testActor(), ticket.TicketID, nil); err == nil {
		t.Fatal("nil model must fail")
	}
	model := &fakeSummaryModel{available: false}
	if _, err := svc.GenerateSummary(context.Background(), testActor(), ticket.TicketID, model); err == nil {
		t.Fatal("unavailable model must fail")
	}
}

func TestGenerateSummaryEmptyOutputRejected(t *testing.T) {
	svc := NewService(newMemRepo())
	ticket := createTestTicket(t, svc)
	model := &fakeSummaryModel{available: true, out: "  "}
	if _, err := svc.GenerateSummary(context.Background(), testActor(), ticket.TicketID, model); err == nil {
		t.Fatal("empty model output must be rejected")
	}
}

func TestGenerateSummaryModelErrorPropagates(t *testing.T) {
	svc := NewService(newMemRepo())
	ticket := createTestTicket(t, svc)
	model := &fakeSummaryModel{available: true, err: errors.New("model down")}
	if _, err := svc.GenerateSummary(context.Background(), testActor(), ticket.TicketID, model); err == nil {
		t.Fatal("model error must propagate")
	}
}
