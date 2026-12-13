package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/alert/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 批次 2 数据范围过滤单测：钉住严格语义——
// team 范围用户按 owner_team 收窄、无非 team 范围用户空集短路、
// all/无范围用户不过滤、无端口或无操作者时保持接入前行为。

type recordingAlertRepo struct {
	listCalled     bool
	countCalled    int
	lastFilter     domain.AlertFilter
	rows           []domain.Alert
	visible        bool
	visibleErr     error
	visibleChecked bool
	visibleAlertID string
	visibleTeams   []string
	getByIDAlert   *domain.Alert
}

func (r *recordingAlertRepo) Create(context.Context, *domain.Alert) error { return nil }
func (r *recordingAlertRepo) Update(context.Context, *domain.Alert) error { return nil }
func (r *recordingAlertRepo) GetByID(_ context.Context, alertID string) (*domain.Alert, error) {
	if r.getByIDAlert != nil && r.getByIDAlert.ID == alertID {
		cp := *r.getByIDAlert
		return &cp, nil
	}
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

func (r *recordingAlertRepo) VisibleInOwnerTeams(_ context.Context, alertID string, teams []string) (bool, error) {
	r.visibleChecked = true
	r.visibleAlertID = alertID
	r.visibleTeams = teams
	return r.visible, r.visibleErr
}

// 批次 Z4a 详情对象级收窄单测：与列表同一 owner_team 派生链，
// 404（不存在）先于 403（范围外）语义分离、非 team 范围严格拒绝、
// all/无操作者/无端口保持既有行为。

func detailTestService(repo *recordingAlertRepo, resolver OwnerTeamScopeResolver) *AlertService {
	return newScopeTestService(repo, resolver)
}

func TestAlertService_GetDetailInScopePasses(t *testing.T) {
	repo := &recordingAlertRepo{getByIDAlert: &domain.Alert{ID: "a1"}, visible: true}
	svc := detailTestService(repo, stubOwnerTeamScopeResolver{teams: []string{"ops-team"}})
	detail, err := svc.GetDetail(context.Background(), "a1", "u1")
	if err != nil {
		t.Fatalf("in-scope detail must pass: %v", err)
	}
	if detail == nil || detail.Alert.ID != "a1" {
		t.Fatalf("detail missing: %+v", detail)
	}
	if !repo.visibleChecked || repo.visibleAlertID != "a1" {
		t.Fatalf("visibility must be checked with alert id, got %+v", repo.visibleAlertID)
	}
	if len(repo.visibleTeams) != 1 || repo.visibleTeams[0] != "ops-team" {
		t.Fatalf("teams must propagate to visibility check: %+v", repo.visibleTeams)
	}
}

func TestAlertService_GetDetailOutOfScopeDenied(t *testing.T) {
	repo := &recordingAlertRepo{getByIDAlert: &domain.Alert{ID: "a1"}, visible: false}
	svc := detailTestService(repo, stubOwnerTeamScopeResolver{teams: []string{"ops-team"}})
	detail, err := svc.GetDetail(context.Background(), "a1", "u1")
	if err == nil {
		t.Fatal("out-of-scope detail must be denied")
	}
	if detail != nil {
		t.Fatal("denied detail must not return any alert fields")
	}
	if got := string(apperr.CodeOf(err)); got != "PERMISSION_DENIED" {
		t.Fatalf("error code = %q, want PERMISSION_DENIED", got)
	}
}

func TestAlertService_GetDetailNotFoundPrecedesScopeDenial(t *testing.T) {
	// 不存在的告警返回 not found 而非 scope denied——语义分离与证据详情先例一致。
	repo := &recordingAlertRepo{getByIDAlert: nil}
	svc := detailTestService(repo, stubOwnerTeamScopeResolver{teams: []string{"ops-team"}})
	_, err := svc.GetDetail(context.Background(), "a-missing", "u1")
	if err == nil {
		t.Fatal("missing alert must error")
	}
	if got := string(apperr.CodeOf(err)); got == "PERMISSION_DENIED" {
		t.Fatalf("missing alert must not collapse into scope denial, got %q", got)
	}
}

func TestAlertService_GetDetailNonTeamScopeUserDenied(t *testing.T) {
	// 仅 department/region/tag/custom 范围用户：v1 无 team 约束载体，严格语义拒绝。
	repo := &recordingAlertRepo{getByIDAlert: &domain.Alert{ID: "a1"}}
	svc := detailTestService(repo, stubOwnerTeamScopeResolver{teams: nil, hasAll: false})
	_, err := svc.GetDetail(context.Background(), "a1", "u1")
	if err == nil {
		t.Fatal("non-team-scope user must be denied")
	}
	if repo.visibleChecked {
		t.Fatal("empty teams must short-circuit before visibility query")
	}
}

func TestAlertService_GetDetailHasAllSkipsCheck(t *testing.T) {
	repo := &recordingAlertRepo{getByIDAlert: &domain.Alert{ID: "a1"}}
	svc := detailTestService(repo, stubOwnerTeamScopeResolver{hasAll: true})
	if _, err := svc.GetDetail(context.Background(), "a1", "u1"); err != nil {
		t.Fatalf("has-all user must pass: %v", err)
	}
	if repo.visibleChecked {
		t.Fatal("has-all user must not hit visibility query")
	}
}

func TestAlertService_GetDetailNoActorOrResolverKeepsLegacy(t *testing.T) {
	repo := &recordingAlertRepo{getByIDAlert: &domain.Alert{ID: "a1"}}
	svc := detailTestService(repo, stubOwnerTeamScopeResolver{teams: []string{"ops-team"}})
	if _, err := svc.GetDetail(context.Background(), "a1", ""); err != nil {
		t.Fatalf("empty actor must keep legacy behavior: %v", err)
	}
	svcNoResolver := detailTestService(repo, nil)
	if _, err := svcNoResolver.GetDetail(context.Background(), "a1", "u1"); err != nil {
		t.Fatalf("no resolver must keep legacy behavior: %v", err)
	}
}

func TestAlertService_GetDetailScopeResolverErrorPropagates(t *testing.T) {
	repo := &recordingAlertRepo{getByIDAlert: &domain.Alert{ID: "a1"}}
	svc := detailTestService(repo, stubOwnerTeamScopeResolver{err: errors.New("grant load failed")})
	_, err := svc.GetDetail(context.Background(), "a1", "u1")
	if err == nil {
		t.Fatal("resolver error must propagate (fail-closed)")
	}
	if repo.visibleChecked {
		t.Fatal("resolver failure must not reach visibility query")
	}
}

// 批次 G2：写动作对象级收窄——acknowledge/assign/start-processing/recover/close/
// silence/unsilence/comment/ai-analysis 与详情同一 owner_team 派生链判定，404 先于 403。

func writeScopeService(repo *recordingAlertRepo, resolver OwnerTeamScopeResolver) *AlertService {
	svc := NewAlertService(repo, &fakeEventRepo{}, nil, NoopAuditRecorder{})
	if resolver != nil {
		svc.SetOwnerTeamScopeResolver(resolver)
	}
	return svc
}

func TestAlertWriteScopeAcknowledgeDeniedWhenInvisible(t *testing.T) {
	repo := &recordingAlertRepo{getByIDAlert: &domain.Alert{ID: "a1", Status: domain.StatusNew}, visible: false}
	svc := writeScopeService(repo, stubOwnerTeamScopeResolver{teams: []string{"ops-team"}})
	_, err := svc.Acknowledge(context.Background(), "a1", Actor{UserID: "u2"}, "")
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("invisible alert acknowledge must be denied, got: %v", err)
	}
}

func TestAlertWriteScopeCommentDeniedWhenInvisible(t *testing.T) {
	repo := &recordingAlertRepo{getByIDAlert: &domain.Alert{ID: "a1", Status: domain.StatusNew}, visible: false}
	svc := writeScopeService(repo, stubOwnerTeamScopeResolver{teams: []string{"ops-team"}})
	_, err := svc.Comment(context.Background(), "a1", Actor{UserID: "u2"}, "note")
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("invisible alert comment must be denied, got: %v", err)
	}
}

func TestAlertWriteScopeSilenceDeniedWhenInvisible(t *testing.T) {
	repo := &recordingAlertRepo{getByIDAlert: &domain.Alert{ID: "a1", Status: domain.StatusNew}, visible: false}
	svc := writeScopeService(repo, stubOwnerTeamScopeResolver{teams: []string{"ops-team"}})
	_, err := svc.Silence(context.Background(), "a1", Actor{UserID: "u2"}, "reason", 3600)
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("invisible alert silence must be denied, got: %v", err)
	}
}

func TestAlertWriteScopeNotFoundBeforeDenied(t *testing.T) {
	repo := &recordingAlertRepo{visible: false}
	svc := writeScopeService(repo, stubOwnerTeamScopeResolver{teams: []string{"ops-team"}})
	_, err := svc.Acknowledge(context.Background(), "missing", Actor{UserID: "u2"}, "")
	if apperr.CodeOf(err) == apperr.CodePermissionDenied {
		t.Fatalf("404 must precede 403, got permission denied for missing alert")
	}
	if err == nil {
		t.Fatalf("missing alert must error")
	}
}

func TestAlertWriteScopeVisiblePassesGate(t *testing.T) {
	repo := &recordingAlertRepo{getByIDAlert: &domain.Alert{ID: "a1", Status: domain.StatusNew}, visible: true}
	svc := writeScopeService(repo, stubOwnerTeamScopeResolver{teams: []string{"ops-team"}})
	out, err := svc.Acknowledge(context.Background(), "a1", Actor{UserID: "u2"}, "")
	if err != nil {
		t.Fatalf("visible alert must pass scope gate, got: %v", err)
	}
	if out.Status != string(domain.StatusAcknowledged) {
		t.Fatalf("acknowledge must complete, got %s", out.Status)
	}
}

func TestAlertWriteScopeHasAllSkipsGate(t *testing.T) {
	repo := &recordingAlertRepo{getByIDAlert: &domain.Alert{ID: "a1", Status: domain.StatusNew}, visible: false}
	svc := writeScopeService(repo, stubOwnerTeamScopeResolver{hasAll: true})
	_, err := svc.Acknowledge(context.Background(), "a1", Actor{UserID: "u2"}, "")
	if apperr.CodeOf(err) == apperr.CodePermissionDenied {
		t.Fatalf("has-all user must skip scope gate, got: %v", err)
	}
	if repo.visibleChecked {
		t.Fatalf("has-all user must not trigger visibility query")
	}
}
