package application

import (
	"context"
	"errors"
	"testing"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// task_service_scope_test.go 批次 Z4b 数据范围过滤单测：
// 列表创建者腿+告警派生腿注入、详情对象级判定、strictEmpty 只剩创建者腿、
// all/无操作者/无端口保持接入前行为、解析失败 fail-closed。

type scopeRecordingTaskRepo struct {
	lastFilter     domain.TaskFilter
	listCalled     bool
	visible        bool
	visibleErr     error
	visibleChecked bool
	visibleTaskID  string
	visibleUser    string
	visibleTeams   []string
	task           *domain.Task
}

func (r *scopeRecordingTaskRepo) Create(context.Context, *domain.Task) error { return nil }
func (r *scopeRecordingTaskRepo) Update(_ context.Context, task *domain.Task) error {
	return nil
}
func (r *scopeRecordingTaskRepo) UpdateStatusIf(_ context.Context, taskID string, fromStatus, toStatus domain.TaskStatus, mutator func(*domain.Task)) (*domain.Task, error) {
	return nil, domain.ErrNotFound
}
func (r *scopeRecordingTaskRepo) GetByID(_ context.Context, taskID string) (*domain.Task, error) {
	if r.task != nil && r.task.ID == taskID {
		cp := *r.task
		return &cp, nil
	}
	return nil, domain.ErrNotFound
}
func (r *scopeRecordingTaskRepo) List(_ context.Context, filter domain.TaskFilter) ([]domain.Task, error) {
	r.listCalled = true
	r.lastFilter = filter
	return []domain.Task{}, nil
}
func (r *scopeRecordingTaskRepo) Count(_ context.Context, filter domain.TaskFilter) (int64, error) {
	return 0, nil
}
func (r *scopeRecordingTaskRepo) VisibleForUser(_ context.Context, taskID, userID string, teams []string) (bool, error) {
	r.visibleChecked = true
	r.visibleTaskID = taskID
	r.visibleUser = userID
	r.visibleTeams = teams
	return r.visible, r.visibleErr
}

type execStubScopeResolver struct {
	teams  []string
	hasAll bool
	err    error
}

func (s execStubScopeResolver) ResolveAccessibleOwnerTeams(context.Context, string) ([]string, bool, error) {
	return s.teams, s.hasAll, s.err
}

func newScopeTaskService(repo *scopeRecordingTaskRepo, resolver OwnerTeamScopeResolver) *TaskService {
	svc := NewTaskService(repo, newFakeStepRepo(), nil, nil, nil, NoopAuditRecorder{}, nil, nil, nil)
	if resolver != nil {
		svc.SetOwnerTeamScopeResolver(resolver)
	}
	return svc
}

func TestTaskListScopeInjectsCreatorAndTeams(t *testing.T) {
	repo := &scopeRecordingTaskRepo{}
	svc := newScopeTaskService(repo, execStubScopeResolver{teams: []string{"ops-team"}})
	if _, _, err := svc.List(context.Background(), TaskListQuery{Page: 1, PageSize: 10, ActorUserID: "u1"}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if repo.lastFilter.ScopeCreator != "u1" {
		t.Fatalf("creator leg missing: %+v", repo.lastFilter)
	}
	if len(repo.lastFilter.ScopeOwnerTeams) != 1 || repo.lastFilter.ScopeOwnerTeams[0] != "ops-team" {
		t.Fatalf("teams leg missing: %+v", repo.lastFilter.ScopeOwnerTeams)
	}
}

func TestTaskListScopeStrictEmptyKeepsCreatorLegOnly(t *testing.T) {
	// 仅非 team 范围用户：告警派生腿不存在，但创建者腿仍然有效——
	// 与告警严格空集语义不同，本人创建的执行始终可见。
	repo := &scopeRecordingTaskRepo{}
	svc := newScopeTaskService(repo, execStubScopeResolver{teams: nil, hasAll: false})
	if _, _, err := svc.List(context.Background(), TaskListQuery{Page: 1, PageSize: 10, ActorUserID: "u1"}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if repo.lastFilter.ScopeCreator != "u1" {
		t.Fatalf("creator leg must survive strict-empty: %+v", repo.lastFilter)
	}
	if len(repo.lastFilter.ScopeOwnerTeams) != 0 {
		t.Fatalf("teams leg must be empty: %+v", repo.lastFilter.ScopeOwnerTeams)
	}
}

func TestTaskListScopeHasAllSkipsFiltering(t *testing.T) {
	repo := &scopeRecordingTaskRepo{}
	svc := newScopeTaskService(repo, execStubScopeResolver{hasAll: true})
	if _, _, err := svc.List(context.Background(), TaskListQuery{Page: 1, PageSize: 10, ActorUserID: "u1"}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if repo.lastFilter.ScopeCreator != "" {
		t.Fatalf("has-all user must not be scoped: %+v", repo.lastFilter)
	}
}

func TestTaskListScopeNoActorOrResolverKeepsLegacy(t *testing.T) {
	repo := &scopeRecordingTaskRepo{}
	svc := newScopeTaskService(repo, execStubScopeResolver{teams: []string{"ops-team"}})
	if _, _, err := svc.List(context.Background(), TaskListQuery{Page: 1, PageSize: 10}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if repo.lastFilter.ScopeCreator != "" {
		t.Fatal("no actor must not scope")
	}
	svcNoResolver := newScopeTaskService(repo, nil)
	repo.lastFilter = domain.TaskFilter{}
	if _, _, err := svcNoResolver.List(context.Background(), TaskListQuery{Page: 1, PageSize: 10, ActorUserID: "u1"}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if repo.lastFilter.ScopeCreator != "" {
		t.Fatal("no resolver must not scope")
	}
}

func TestTaskListScopeResolverErrorFailsClosed(t *testing.T) {
	repo := &scopeRecordingTaskRepo{}
	svc := newScopeTaskService(repo, execStubScopeResolver{err: errors.New("grant load failed")})
	repo.listCalled = false
	if _, _, err := svc.List(context.Background(), TaskListQuery{Page: 1, PageSize: 10, ActorUserID: "u1"}); err == nil {
		t.Fatal("resolver error must propagate")
	}
	if repo.listCalled {
		t.Fatal("resolver failure must not reach repository")
	}
}

func TestTaskDetailScopeVisiblePasses(t *testing.T) {
	repo := &scopeRecordingTaskRepo{task: &domain.Task{ID: "t1", CreatedBy: "someone-else"}, visible: true}
	svc := newScopeTaskService(repo, execStubScopeResolver{teams: []string{"ops-team"}})
	detail, err := svc.GetDetail(context.Background(), "t1", "u1")
	if err != nil {
		t.Fatalf("visible detail must pass: %v", err)
	}
	if detail == nil {
		t.Fatal("detail missing")
	}
	if !repo.visibleChecked || repo.visibleUser != "u1" || repo.visibleTaskID != "t1" {
		t.Fatalf("visibility check wrong: %+v", repo)
	}
}

func TestTaskDetailScopeDeniedReturnsNothing(t *testing.T) {
	repo := &scopeRecordingTaskRepo{task: &domain.Task{ID: "t1", CreatedBy: "someone-else"}, visible: false}
	svc := newScopeTaskService(repo, execStubScopeResolver{teams: []string{"ops-team"}})
	detail, err := svc.GetDetail(context.Background(), "t1", "u1")
	if err == nil {
		t.Fatal("out-of-scope detail must be denied")
	}
	if detail != nil {
		t.Fatal("denied detail must not return task fields")
	}
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("code = %q, want PERMISSION_DENIED", apperr.CodeOf(err))
	}
}

func TestTaskDetailNotFoundPrecedesScopeDenial(t *testing.T) {
	repo := &scopeRecordingTaskRepo{}
	svc := newScopeTaskService(repo, execStubScopeResolver{teams: []string{"ops-team"}})
	_, err := svc.GetDetail(context.Background(), "t-missing", "u1")
	if err == nil {
		t.Fatal("missing task must error")
	}
	if apperr.CodeOf(err) == apperr.CodePermissionDenied {
		t.Fatal("missing task must not collapse into scope denial")
	}
}

func TestTaskDetailHasAllSkipsCheck(t *testing.T) {
	repo := &scopeRecordingTaskRepo{task: &domain.Task{ID: "t1"}}
	svc := newScopeTaskService(repo, execStubScopeResolver{hasAll: true})
	if _, err := svc.GetDetail(context.Background(), "t1", "u1"); err != nil {
		t.Fatalf("has-all must pass: %v", err)
	}
	if repo.visibleChecked {
		t.Fatal("has-all must not hit visibility query")
	}
}

func TestTaskDetailNoActorKeepsLegacy(t *testing.T) {
	repo := &scopeRecordingTaskRepo{task: &domain.Task{ID: "t1"}}
	svc := newScopeTaskService(repo, execStubScopeResolver{teams: []string{"ops-team"}})
	if _, err := svc.GetDetail(context.Background(), "t1", ""); err != nil {
		t.Fatalf("empty actor must keep legacy behavior: %v", err)
	}
	if repo.visibleChecked {
		t.Fatal("empty actor must not hit visibility query")
	}
}

// 批次 G2：写动作对象级收窄——confirm/reject/execute/rollback 与详情同一谓词，
// 404 先于 403（不存在判 not-found，存在但不可见判 permission-denied）。

func TestTaskWriteScopeConfirmDeniedWhenInvisible(t *testing.T) {
	repo := &scopeRecordingTaskRepo{
		visible: false,
		task:    &domain.Task{ID: "t1", Status: domain.StatusPendingConfirm},
	}
	svc := newScopeTaskService(repo, execStubScopeResolver{teams: []string{"ops-team"}})
	_, err := svc.Confirm(context.Background(), "t1", Actor{UserID: "u2"}, ConfirmTaskInput{Confirm: true, ConfirmText: "CONFIRM"})
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("invisible task confirm must be denied, got: %v", err)
	}
}

func TestTaskWriteScopeRejectDeniedWhenInvisible(t *testing.T) {
	repo := &scopeRecordingTaskRepo{
		visible: false,
		task:    &domain.Task{ID: "t1", Status: domain.StatusPendingConfirm},
	}
	svc := newScopeTaskService(repo, execStubScopeResolver{teams: []string{"ops-team"}})
	_, err := svc.Confirm(context.Background(), "t1", Actor{UserID: "u2"}, ConfirmTaskInput{Confirm: false})
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("invisible task reject must be denied, got: %v", err)
	}
}

func TestTaskWriteScopeExecuteDeniedWhenInvisible(t *testing.T) {
	repo := &scopeRecordingTaskRepo{
		visible: false,
		task:    &domain.Task{ID: "t1", Status: domain.StatusPendingExecute},
	}
	svc := newScopeTaskService(repo, execStubScopeResolver{teams: []string{"ops-team"}})
	// Execute 依赖 steps 仓储——收窄判定必须在步骤装载前触发，nil steps 不影响断言。
	_, err := svc.Execute(context.Background(), "t1", Actor{UserID: "u2"})
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("invisible task execute must be denied, got: %v", err)
	}
}

func TestTaskWriteScopeNotFoundBeforeDenied(t *testing.T) {
	repo := &scopeRecordingTaskRepo{visible: false}
	svc := newScopeTaskService(repo, execStubScopeResolver{teams: []string{"ops-team"}})
	_, err := svc.Confirm(context.Background(), "missing", Actor{UserID: "u2"}, ConfirmTaskInput{Confirm: true, ConfirmText: "CONFIRM"})
	if apperr.CodeOf(err) == apperr.CodePermissionDenied {
		t.Fatalf("404 must precede 403, got permission denied for missing task")
	}
	if err == nil {
		t.Fatalf("missing task must error")
	}
}

func TestTaskWriteScopeVisiblePassesGate(t *testing.T) {
	repo := &scopeRecordingTaskRepo{
		visible: true,
		task:    &domain.Task{ID: "t1", Status: domain.StatusPendingConfirm},
	}
	svc := newScopeTaskService(repo, execStubScopeResolver{teams: []string{"ops-team"}})
	_, err := svc.Confirm(context.Background(), "t1", Actor{UserID: "u2"}, ConfirmTaskInput{Confirm: true, ConfirmText: "CONFIRM"})
	if apperr.CodeOf(err) == apperr.CodePermissionDenied {
		t.Fatalf("visible task must pass scope gate, got: %v", err)
	}
}

func TestTaskWriteScopeHasAllSkipsGate(t *testing.T) {
	repo := &scopeRecordingTaskRepo{
		visible: false,
		task:    &domain.Task{ID: "t1", Status: domain.StatusPendingConfirm},
	}
	svc := newScopeTaskService(repo, execStubScopeResolver{hasAll: true})
	_, err := svc.Confirm(context.Background(), "t1", Actor{UserID: "u2"}, ConfirmTaskInput{Confirm: true, ConfirmText: "CONFIRM"})
	if apperr.CodeOf(err) == apperr.CodePermissionDenied {
		t.Fatalf("has-all user must skip scope gate, got: %v", err)
	}
	if repo.visibleChecked {
		t.Fatalf("has-all user must not trigger visibility query")
	}
}
