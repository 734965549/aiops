package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/alert/domain"
)

// 批次 2 数据范围过滤单测：钉住严格语义——
// team 范围用户按 owner_team 收窄、无非 team 范围用户空集短路、
// all/无范围用户不过滤、无端口或无操作者时保持接入前行为。

type recordingAlertRepo struct {
	listCalled  bool
	countCalled int
	lastFilter  domain.AlertFilter
	rows        []domain.Alert
}

func (r *recordingAlertRepo) Create(context.Context, *domain.Alert) error { return nil }
func (r *recordingAlertRepo) Update(context.Context, *domain.Alert) error { return nil }
func (r *recordingAlertRepo) GetByID(context.Context, string) (*domain.Alert, error) {
	return nil, domain.ErrNotFound
}
func (r *recordingAlertRepo) FindActiveByDedupKey(context.Context, string, string) (*domain.Alert, error) {
	return nil, domain.ErrNotFound
}
func (r *recordingAlertRepo) FindLatestByDedupKey(context.Context, string, string) (*domain.Alert, error) {
	return nil, domain.ErrNotFound
}
func (r *recordingAlertRepo) MaxLifecycleSeq(context.Context, string) (int, error) { return 0, nil }
func (r *recordingAlertRepo) List(_ context.Context, filter domain.AlertFilter) ([]domain.Alert, error) {
	r.listCalled = true
	r.lastFilter = filter
	return r.rows, nil
}
func (r *recordingAlertRepo) ListExpiredSilenced(context.Context, time.Time, int) ([]domain.Alert, error) {
	return nil, nil
}
func (r *recordingAlertRepo) Count(context.Context, domain.AlertFilter) (int64, error) {
	r.countCalled++
	return int64(len(r.rows)), nil
}

type stubOwnerTeamScopeResolver struct {
	teams  []string
	hasAll bool
	err    error
}

func (s stubOwnerTeamScopeResolver) ResolveAccessibleOwnerTeams(context.Context, string) ([]string, bool, error) {
	return s.teams, s.hasAll, s.err
}

func newScopeTestService(repo *recordingAlertRepo, resolver OwnerTeamScopeResolver) *AlertService {
	svc := NewAlertService(repo, nil, nil, nil)
	if resolver != nil {
		svc.SetOwnerTeamScopeResolver(resolver)
	}
	return svc
}

func TestAlertService_ListDataScopeTeamScopeNarrowsFilter(t *testing.T) {
	repo := &recordingAlertRepo{rows: []domain.Alert{{ID: "a1"}}}
	svc := newScopeTestService(repo, stubOwnerTeamScopeResolver{teams: []string{"ops-team", "sre-team"}})

	items, total, err := svc.List(context.Background(), AlertListQuery{Page: 1, PageSize: 10, ActorUserID: "u1"})
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if total != 1 || len(items) != 1 {
		t.Fatalf("expected 1 item, got total=%d len=%d", total, len(items))
	}
	if len(repo.lastFilter.OwnerTeams) != 2 || repo.lastFilter.OwnerTeams[0] != "ops-team" {
		t.Fatalf("expected OwnerTeams passed to repo filter, got %+v", repo.lastFilter.OwnerTeams)
	}
}

func TestAlertService_ListDataScopeEmptyTeamsShortCircuits(t *testing.T) {
	repo := &recordingAlertRepo{}
	svc := newScopeTestService(repo, stubOwnerTeamScopeResolver{teams: nil, hasAll: false})

	items, total, err := svc.List(context.Background(), AlertListQuery{Page: 1, PageSize: 10, ActorUserID: "u1"})
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if total != 0 || len(items) != 0 {
		t.Fatalf("expected empty result for non-team-scope user, got total=%d", total)
	}
	if repo.listCalled || repo.countCalled > 0 {
		t.Fatal("strict empty semantics must not hit the repository")
	}
}

func TestAlertService_ListDataScopeHasAllSkipsFiltering(t *testing.T) {
	repo := &recordingAlertRepo{}
	svc := newScopeTestService(repo, stubOwnerTeamScopeResolver{hasAll: true})

	if _, _, err := svc.List(context.Background(), AlertListQuery{Page: 1, PageSize: 10, ActorUserID: "u1"}); err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if len(repo.lastFilter.OwnerTeams) != 0 {
		t.Fatalf("hasAll user must not be narrowed, got %+v", repo.lastFilter.OwnerTeams)
	}
}

func TestAlertService_ListDataScopeNoResolverKeepsLegacyBehavior(t *testing.T) {
	repo := &recordingAlertRepo{}
	svc := newScopeTestService(repo, nil)

	if _, _, err := svc.List(context.Background(), AlertListQuery{Page: 1, PageSize: 10, ActorUserID: "u1"}); err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if len(repo.lastFilter.OwnerTeams) != 0 {
		t.Fatal("without resolver the filter must stay empty")
	}
}

func TestAlertService_ListDataScopeNoActorKeepsLegacyBehavior(t *testing.T) {
	repo := &recordingAlertRepo{}
	svc := newScopeTestService(repo, stubOwnerTeamScopeResolver{teams: []string{"ops-team"}})

	if _, _, err := svc.List(context.Background(), AlertListQuery{Page: 1, PageSize: 10}); err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if len(repo.lastFilter.OwnerTeams) != 0 {
		t.Fatal("without actor the filter must stay empty")
	}
}

func TestAlertService_ListDataScopeResolverErrorPropagates(t *testing.T) {
	repo := &recordingAlertRepo{}
	svc := newScopeTestService(repo, stubOwnerTeamScopeResolver{err: errors.New("grant load failed")})

	_, _, err := svc.List(context.Background(), AlertListQuery{Page: 1, PageSize: 10, ActorUserID: "u1"})
	if err == nil {
		t.Fatal("resolver error must propagate")
	}
	if repo.listCalled {
		t.Fatal("repository must not be queried when scope resolution fails")
	}
}
