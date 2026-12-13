package application

import (
	"context"
	"errors"
	"testing"

	"github.com/734965549/aiops/internal/ticket/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// service_scope_test.go 批次 G1 工单数据范围单测：
// 列表注入、对象级判定（无 alert 链接全员可见/协同关系腿/派生链腿）、
// 404 先于 403、写动作收窄、hasAll/无端口保持接入前行为、解析失败 fail-closed。

type stubTicketScopeResolver struct {
	teams  []string
	hasAll bool
	err    error
}

func (s stubTicketScopeResolver) ResolveAccessibleOwnerTeams(context.Context, string) ([]string, bool, error) {
	return s.teams, s.hasAll, s.err
}

func newScopeService(repo domain.Repository, resolver OwnerTeamScopeResolver) *Service {
	svc := NewService(repo)
	if resolver != nil {
		svc.SetOwnerTeamScopeResolver(resolver)
	}
	return svc
}

func seedTicket(t *testing.T, svc *Service, creator, title string) *domain.Ticket {
	t.Helper()
	ticket, err := svc.Create(context.Background(), Actor{UserID: creator}, TicketInput{Title: title})
	if err != nil {
		t.Fatalf("create ticket: %v", err)
	}
	return ticket
}

func TestTicketListScopeInjectsPredicate(t *testing.T) {
	// memRepo 不求值 SQL 腿——以捕获 filter 的仓储包装钉住服务层确实注入 scope 参数。
	repo := newMemRepo()
	capturing := &captureFilterRepo{memRepo: repo}
	svc := newScopeService(capturing, stubTicketScopeResolver{teams: []string{"ops-team"}})
	if _, _, err := svc.List(context.Background(), domain.Filter{}, "u1"); err != nil {
		t.Fatalf("list: %v", err)
	}
	if capturing.lastFilter.ScopeUserID != "u1" {
		t.Fatalf("scope user not injected: %+v", capturing.lastFilter)
	}
	if len(capturing.lastFilter.ScopeOwnerTeams) != 1 || capturing.lastFilter.ScopeOwnerTeams[0] != "ops-team" {
		t.Fatalf("scope teams not injected: %+v", capturing.lastFilter.ScopeOwnerTeams)
	}
}

type captureFilterRepo struct {
	*memRepo
	lastFilter domain.Filter
}

func (r *captureFilterRepo) List(ctx context.Context, filter domain.Filter) ([]domain.Ticket, error) {
	r.lastFilter = filter
	return r.memRepo.List(ctx, filter)
}

func (r *captureFilterRepo) Count(ctx context.Context, filter domain.Filter) (int64, error) {
	return r.memRepo.Count(ctx, filter)
}

func TestTicketListScopeHasAllSkipsFiltering(t *testing.T) {
	repo := newMemRepo()
	capturing := &captureFilterRepo{memRepo: repo}
	svc := newScopeService(capturing, stubTicketScopeResolver{hasAll: true})
	if _, _, err := svc.List(context.Background(), domain.Filter{}, "u1"); err != nil {
		t.Fatalf("list: %v", err)
	}
	if capturing.lastFilter.ScopeUserID != "" {
		t.Fatalf("has-all user must not be scoped: %+v", capturing.lastFilter)
	}
}

func TestTicketGetNoAlertLinkVisibleToAll(t *testing.T) {
	repo := newMemRepo()
	svc := newScopeService(repo, stubTicketScopeResolver{teams: []string{"ops-team"}})
	ticket := seedTicket(t, svc, "u-creator", "general collaboration")
	// 无 alert 链接的工单：无关用户 u-stranger 可见（对齐 G3 非告警来源全员可见）。
	got, err := svc.Get(context.Background(), ticket.TicketID, "u-stranger")
	if err != nil {
		t.Fatalf("ticket without alert link must be visible to all: %v", err)
	}
	if got.TicketID != ticket.TicketID {
		t.Fatalf("wrong ticket: %+v", got)
	}
}

func TestTicketGetAlertLinkedStrangerDenied(t *testing.T) {
	repo := newMemRepo()
	svc := newScopeService(repo, stubTicketScopeResolver{teams: []string{"ops-team"}})
	ticket := seedTicket(t, svc, "u-creator", "alert handling")
	if err := svc.AddLink(context.Background(), Actor{UserID: "u-creator"}, ticket.TicketID, "alert", "a-1"); err != nil {
		t.Fatalf("add link: %v", err)
	}
	// 有 alert 链接且派生链未命中：无关用户拒绝。
	_, err := svc.Get(context.Background(), ticket.TicketID, "u-stranger")
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("alert-linked stranger must be denied, got: %v", err)
	}
	// 创建者本人仍可见（协同关系腿）。
	if _, err := svc.Get(context.Background(), ticket.TicketID, "u-creator"); err != nil {
		t.Fatalf("creator must remain visible: %v", err)
	}
}

func TestTicketGetAlertLinkedParticipantVisible(t *testing.T) {
	repo := newMemRepo()
	svc := newScopeService(repo, stubTicketScopeResolver{teams: []string{"ops-team"}})
	ticket := seedTicket(t, svc, "u-creator", "alert handling")
	if err := svc.AddLink(context.Background(), Actor{UserID: "u-creator"}, ticket.TicketID, "alert", "a-1"); err != nil {
		t.Fatalf("add link: %v", err)
	}
	if err := svc.AddParticipant(context.Background(), Actor{UserID: "u-creator"}, ticket.TicketID, "u-member", "Member", "watcher"); err != nil {
		t.Fatalf("add participant: %v", err)
	}
	if _, err := svc.Get(context.Background(), ticket.TicketID, "u-member"); err != nil {
		t.Fatalf("participant must remain visible: %v", err)
	}
}

func TestTicketGetAlertChainHitVisible(t *testing.T) {
	repo := newMemRepo()
	repo.alertChainHit = true
	svc := newScopeService(repo, stubTicketScopeResolver{teams: []string{"ops-team"}})
	ticket := seedTicket(t, svc, "u-creator", "alert handling")
	if err := svc.AddLink(context.Background(), Actor{UserID: "u-creator"}, ticket.TicketID, "alert", "a-1"); err != nil {
		t.Fatalf("add link: %v", err)
	}
	if _, err := svc.Get(context.Background(), ticket.TicketID, "u-stranger"); err != nil {
		t.Fatalf("owner-team chain hit must be visible: %v", err)
	}
	if len(repo.visibleTeams) != 1 || repo.visibleTeams[0] != "ops-team" {
		t.Fatalf("teams must propagate to visibility check: %+v", repo.visibleTeams)
	}
}

func TestTicketWriteScopeTransitionDeniedWhenInvisible(t *testing.T) {
	repo := newMemRepo()
	svc := newScopeService(repo, stubTicketScopeResolver{teams: []string{"ops-team"}})
	ticket := seedTicket(t, svc, "u-creator", "alert handling")
	if err := svc.AddLink(context.Background(), Actor{UserID: "u-creator"}, ticket.TicketID, "alert", "a-1"); err != nil {
		t.Fatalf("add link: %v", err)
	}
	_, err := svc.Transition(context.Background(), Actor{UserID: "u-stranger"}, ticket.TicketID, "in_progress")
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("invisible ticket transition must be denied, got: %v", err)
	}
	if _, err := svc.AddComment(context.Background(), Actor{UserID: "u-stranger"}, ticket.TicketID, "note"); apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("invisible ticket comment must be denied, got: %v", err)
	}
}

func TestTicketGetNotFoundBeforeDenied(t *testing.T) {
	repo := newMemRepo()
	svc := newScopeService(repo, stubTicketScopeResolver{teams: []string{"ops-team"}})
	_, err := svc.Get(context.Background(), "missing", "u-stranger")
	if apperr.CodeOf(err) == apperr.CodePermissionDenied {
		t.Fatalf("404 must precede 403, got permission denied for missing ticket")
	}
	if err == nil {
		t.Fatalf("missing ticket must error")
	}
}

func TestTicketScopeResolverErrorFailClosed(t *testing.T) {
	repo := newMemRepo()
	svc := newScopeService(repo, stubTicketScopeResolver{err: errors.New("grant load failed")})
	ticket := seedTicket(t, svc, "u-creator", "any")
	if _, err := svc.Get(context.Background(), ticket.TicketID, "u1"); err == nil {
		t.Fatalf("resolver error must fail closed")
	}
}

func TestTicketNoResolverKeepsLegacyBehavior(t *testing.T) {
	repo := newMemRepo()
	svc := NewService(repo) // 无端口：保持接入前行为
	ticket := seedTicket(t, svc, "u-creator", "any")
	if err := svc.AddLink(context.Background(), Actor{UserID: "u-creator"}, ticket.TicketID, "alert", "a-1"); err != nil {
		t.Fatalf("add link: %v", err)
	}
	if _, err := svc.Get(context.Background(), ticket.TicketID, "u-stranger"); err != nil {
		t.Fatalf("nil resolver must keep legacy open behavior: %v", err)
	}
}
