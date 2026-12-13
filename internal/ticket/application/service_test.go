package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ticket/domain"
)

type memRepo struct {
	tickets      map[string]*domain.Ticket
	participants []domain.Participant
	comments     []domain.Comment
	links        []domain.Link
	attachments  []domain.Attachment
	// 批次 G1 测试钩子：模拟告警派生链命中（跨模块 SQL 腿无法内存求值）。
	alertChainHit bool
	visibleErr    error
	visibleTeams  []string
}

func newMemRepo() *memRepo {
	return &memRepo{tickets: map[string]*domain.Ticket{}}
}

func (r *memRepo) Create(_ context.Context, t *domain.Ticket) error {
	cp := *t
	r.tickets[t.TicketID] = &cp
	return nil
}

func (r *memRepo) Update(_ context.Context, t *domain.Ticket) error {
	if _, ok := r.tickets[t.TicketID]; !ok {
		return domain.ErrNotFound
	}
	cp := *t
	r.tickets[t.TicketID] = &cp
	return nil
}

func (r *memRepo) GetByID(_ context.Context, id string) (*domain.Ticket, error) {
	if t, ok := r.tickets[id]; ok {
		cp := *t
		return &cp, nil
	}
	return nil, domain.ErrNotFound
}

func (r *memRepo) List(context.Context, domain.Filter) ([]domain.Ticket, error) {
	out := []domain.Ticket{}
	for _, t := range r.tickets {
		out = append(out, *t)
	}
	return out, nil
}

func (r *memRepo) Count(context.Context, domain.Filter) (int64, error) {
	return int64(len(r.tickets)), nil
}

// VisibleForUser 内存版谓词求值（批次 G1）：无 alert 链接全员可见；
// 否则需本人相关（creator/assignee/participant）或派生链命中（测试钩子模拟）。
func (r *memRepo) VisibleForUser(_ context.Context, ticketID, userID string, ownerTeams []string) (bool, error) {
	if r.visibleErr != nil {
		return false, r.visibleErr
	}
	r.visibleTeams = append([]string(nil), ownerTeams...)
	t, ok := r.tickets[ticketID]
	if !ok {
		return false, nil
	}
	hasAlertLink := false
	for _, l := range r.links {
		if l.TicketID == ticketID && l.ObjectType == domain.LinkAlert {
			hasAlertLink = true
			break
		}
	}
	if !hasAlertLink {
		return true, nil
	}
	if t.CreatorID == userID || t.AssigneeID == userID {
		return true, nil
	}
	for _, p := range r.participants {
		if p.TicketID == ticketID && p.UserID == userID {
			return true, nil
		}
	}
	return r.alertChainHit, nil
}

func (r *memRepo) AddParticipant(_ context.Context, p *domain.Participant) error {
	for _, existing := range r.participants {
		if existing.TicketID == p.TicketID && existing.UserID == p.UserID && existing.Role == p.Role {
			return nil // 幂等
		}
	}
	r.participants = append(r.participants, *p)
	return nil
}

func (r *memRepo) RemoveParticipant(_ context.Context, ticketID, userID string, role domain.ParticipantRole) error {
	out := r.participants[:0]
	for _, p := range r.participants {
		if !(p.TicketID == ticketID && p.UserID == userID && p.Role == role) {
			out = append(out, p)
		}
	}
	r.participants = out
	return nil
}

func (r *memRepo) ListParticipants(_ context.Context, ticketID string) ([]domain.Participant, error) {
	out := []domain.Participant{}
	for _, p := range r.participants {
		if p.TicketID == ticketID {
			out = append(out, p)
		}
	}
	return out, nil
}

func (r *memRepo) AddComment(_ context.Context, c *domain.Comment) error {
	r.comments = append(r.comments, *c)
	return nil
}

func (r *memRepo) ListComments(_ context.Context, ticketID string) ([]domain.Comment, error) {
	out := []domain.Comment{}
	for _, c := range r.comments {
		if c.TicketID == ticketID {
			out = append(out, c)
		}
	}
	return out, nil
}

func (r *memRepo) AddLink(_ context.Context, l *domain.Link) error {
	for _, existing := range r.links {
		if existing.TicketID == l.TicketID && existing.ObjectType == l.ObjectType && existing.ObjectID == l.ObjectID {
			return nil // 幂等
		}
	}
	r.links = append(r.links, *l)
	return nil
}

func (r *memRepo) RemoveLink(_ context.Context, ticketID string, objectType domain.LinkObjectType, objectID string) error {
	out := r.links[:0]
	removed := false
	for _, l := range r.links {
		if l.TicketID == ticketID && l.ObjectType == objectType && l.ObjectID == objectID {
			removed = true
			continue
		}
		out = append(out, l)
	}
	r.links = out
	if !removed {
		return domain.ErrNotFound
	}
	return nil
}

func (r *memRepo) ListLinks(_ context.Context, ticketID string) ([]domain.Link, error) {
	out := []domain.Link{}
	for _, l := range r.links {
		if l.TicketID == ticketID {
			out = append(out, l)
		}
	}
	return out, nil
}

func (r *memRepo) CreateAttachment(_ context.Context, a *domain.Attachment) error {
	r.attachments = append(r.attachments, *a)
	return nil
}

func (r *memRepo) GetAttachment(_ context.Context, attachmentID string) (*domain.Attachment, error) {
	for _, a := range r.attachments {
		if a.AttachmentID == attachmentID {
			cp := a
			return &cp, nil
		}
	}
	return nil, domain.ErrAttachmentNotFound
}

func (r *memRepo) ListAttachments(_ context.Context, ticketID string) ([]domain.Attachment, error) {
	out := []domain.Attachment{}
	for _, a := range r.attachments {
		if a.TicketID == ticketID {
			out = append(out, a)
		}
	}
	return out, nil
}

func (r *memRepo) DeleteAttachment(_ context.Context, attachmentID string) error {
	for i, a := range r.attachments {
		if a.AttachmentID == attachmentID {
			r.attachments = append(r.attachments[:i], r.attachments[i+1:]...)
			return nil
		}
	}
	return domain.ErrAttachmentNotFound
}

type memAudit struct{ entries []AuditEntry }

func (a *memAudit) Record(_ context.Context, entry AuditEntry) {
	a.entries = append(a.entries, entry)
}

func testActor() Actor {
	return Actor{UserID: "u-1", DisplayName: "ops"}
}

func createTestTicket(t *testing.T, svc *Service) *domain.Ticket {
	t.Helper()
	ticket, err := svc.Create(context.Background(), testActor(), TicketInput{Title: "DB slow", Category: "alert", Priority: "high"})
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	return ticket
}

func TestCreateDefaultsAndAudit(t *testing.T) {
	repo := newMemRepo()
	audit := &memAudit{}
	svc := NewService(repo)
	svc.SetAuditRecorder(audit)
	ticket := createTestTicket(t, svc)
	if ticket.Status != domain.StatusOpen {
		t.Fatalf("initial status must be open: %s", ticket.Status)
	}
	if ticket.Category != domain.CategoryAlert || ticket.Priority != domain.PriorityHigh {
		t.Fatalf("category/priority mismatch: %+v", ticket)
	}
	if len(audit.entries) != 1 || audit.entries[0].Action != "create" {
		t.Fatalf("create audit missing: %+v", audit.entries)
	}
	// 创建者自动成为 participant。
	parts, _ := svc.Participants(context.Background(), ticket.TicketID)
	if len(parts) != 1 || parts[0].UserID != "u-1" {
		t.Fatalf("creator must be participant: %+v", parts)
	}
}

func TestCreateEmptyTitleRejected(t *testing.T) {
	svc := NewService(newMemRepo())
	if _, err := svc.Create(context.Background(), testActor(), TicketInput{Title: "  "}); err == nil {
		t.Fatal("empty title must be rejected")
	}
}

func TestTransitionLifecycleAndReopen(t *testing.T) {
	svc := NewService(newMemRepo())
	ticket := createTestTicket(t, svc)
	ctx := context.Background()

	if _, err := svc.Transition(ctx, testActor(), ticket.TicketID, "resolved"); err == nil {
		t.Fatal("open -> resolved must be rejected (must go through in_progress)")
	}
	if _, err := svc.Transition(ctx, testActor(), ticket.TicketID, "in_progress"); err != nil {
		t.Fatalf("open -> in_progress must pass: %v", err)
	}
	got, err := svc.Transition(ctx, testActor(), ticket.TicketID, "resolved")
	if err != nil {
		t.Fatalf("in_progress -> resolved must pass: %v", err)
	}
	if got.ResolvedAt == nil {
		t.Fatal("resolved_at must be stamped")
	}
	// 驳回重开清除 resolved_at。
	reopened, err := svc.Transition(ctx, testActor(), ticket.TicketID, "in_progress")
	if err != nil {
		t.Fatalf("reject reopen must pass: %v", err)
	}
	if reopened.ResolvedAt != nil {
		t.Fatal("reopen must clear resolved_at")
	}
}

func TestClosedTerminalRejectsUpdate(t *testing.T) {
	svc := NewService(newMemRepo())
	ticket := createTestTicket(t, svc)
	ctx := context.Background()
	_, _ = svc.Transition(ctx, testActor(), ticket.TicketID, "closed")
	if _, err := svc.Update(ctx, testActor(), ticket.TicketID, TicketInput{Title: "new"}); err == nil {
		t.Fatal("closed ticket update must be rejected")
	}
	if _, err := svc.Transition(ctx, testActor(), ticket.TicketID, "open"); err == nil {
		t.Fatal("closed -> any must be rejected")
	}
	if _, err := svc.Assign(ctx, testActor(), ticket.TicketID, "u-2", "bob"); err == nil {
		t.Fatal("closed ticket assign must be rejected")
	}
}

func TestAssignBecomesParticipant(t *testing.T) {
	svc := NewService(newMemRepo())
	ticket := createTestTicket(t, svc)
	if _, err := svc.Assign(context.Background(), testActor(), ticket.TicketID, "u-2", "bob"); err != nil {
		t.Fatalf("assign failed: %v", err)
	}
	parts, _ := svc.Participants(context.Background(), ticket.TicketID)
	found := false
	for _, p := range parts {
		if p.UserID == "u-2" && p.Role == domain.RoleParticipant {
			found = true
		}
	}
	if !found {
		t.Fatalf("assignee must become participant: %+v", parts)
	}
}

func TestCommentAndLinkAudit(t *testing.T) {
	repo := newMemRepo()
	audit := &memAudit{}
	svc := NewService(repo)
	svc.SetAuditRecorder(audit)
	ticket := createTestTicket(t, svc)
	ctx := context.Background()

	if _, err := svc.AddComment(ctx, testActor(), ticket.TicketID, "  "); err == nil {
		t.Fatal("empty comment must be rejected")
	}
	comment, err := svc.AddComment(ctx, testActor(), ticket.TicketID, "investigating")
	if err != nil {
		t.Fatalf("comment failed: %v", err)
	}
	if !strings.HasPrefix(comment.CommentID, "") || comment.Content != "investigating" {
		t.Fatalf("comment malformed: %+v", comment)
	}

	if err := svc.AddLink(ctx, testActor(), ticket.TicketID, "pod", "x"); err == nil {
		t.Fatal("invalid object type must be rejected")
	}
	if err := svc.AddLink(ctx, testActor(), ticket.TicketID, "alert", "al-1"); err != nil {
		t.Fatalf("link failed: %v", err)
	}
	// 幂等：重复关联不报错不重复。
	if err := svc.AddLink(ctx, testActor(), ticket.TicketID, "alert", "al-1"); err != nil {
		t.Fatalf("duplicate link must be idempotent: %v", err)
	}
	links, _ := svc.Links(ctx, ticket.TicketID)
	if len(links) != 1 {
		t.Fatalf("expected 1 link, got %d", len(links))
	}
	// 审计动作目录核验。
	actions := map[string]bool{}
	for _, e := range audit.entries {
		actions[e.Action] = true
	}
	for _, want := range []string{"create", "comment", "add_link"} {
		if !actions[want] {
			t.Errorf("audit action %q missing", want)
		}
	}
}

func TestRemoveLinkNotFound(t *testing.T) {
	svc := NewService(newMemRepo())
	ticket := createTestTicket(t, svc)
	if err := svc.RemoveLink(context.Background(), testActor(), ticket.TicketID, "alert", "nonexistent"); err == nil {
		t.Fatal("removing nonexistent link must fail")
	}
}
