package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	execapp "github.com/734965549/aiops/internal/execution/application"
	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/internal/server"
	"github.com/734965549/aiops/pkg/auth"
	"github.com/734965549/aiops/pkg/config"
	"github.com/gin-gonic/gin"
)

// handler_scope_test.go 批次 Z4b HTTP 层数据范围测试：
// 详情 403 语义、列表 actor 注入、404 先于 403。

type execHTTPStubScopeResolver struct {
	teams  []string
	hasAll bool
	err    error
}

func (s execHTTPStubScopeResolver) ResolveAccessibleOwnerTeams(context.Context, string) ([]string, bool, error) {
	return s.teams, s.hasAll, s.err
}

// scopedVisibleRepo 包装共享 fake 使 VisibleForUser 可控。
type scopedVisibleRepo struct {
	*execHTTPFakeTaskRepo
	visible bool
}

func (r *scopedVisibleRepo) VisibleForUser(context.Context, string, string, []string) (bool, error) {
	return r.visible, nil
}

func newScopedExecutionEngine(t *testing.T, authz *fakeExecHTTPAuthorizer, repo *scopedVisibleRepo, resolver execapp.OwnerTeamScopeResolver) (*gin.Engine, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	jwtMgr, err := auth.NewJWTManager(auth.Options{
		Secret: "execution-http-test-secret-length", Issuer: "aiops-test",
		AccessTTL: time.Hour, RefreshTTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("jwt manager: %v", err)
	}
	token, _, err := jwtMgr.IssueAccess(auth.IssueOptions{UserID: "user-1", Username: "alice"})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	stepRepo := &execHTTPFakeStepRepo{}
	creator := &execHTTPFakeTaskCreator{tasks: repo.execHTTPFakeTaskRepo, steps: stepRepo}
	svc := execapp.NewTaskService(
		repo, stepRepo, creator,
		execHTTPFakeAlertReader{}, execHTTPFakeTimeline{},
		execapp.NoopAuditRecorder{}, nil, nil, nil,
	)
	svc.SetOwnerTeamScopeResolver(resolver)
	handler := NewHandler(svc, nil, nil, nil)
	registrar := NewRegistrar(handler, nil, authz)
	engine := server.NewEngine(server.Options{
		Cfg: &config.Config{
			App:      config.AppConfig{Env: "dev", Timezone: "Asia/Shanghai"},
			Server:   config.ServerConfig{Port: 8080},
			Database: config.DatabaseConfig{Host: "127.0.0.1", Name: "aiops", SSLMode: "disable"},
			Auth:     config.AuthConfig{JWTSecret: config.DefaultJWTSecretPlaceholder},
		},
		Authenticator: auth.NewJWTAuthenticator(jwtMgr),
		Registrars:    []server.RouteRegistrar{registrar},
		StartedAt:     time.Now(),
	})
	return engine, token
}

func execHTTPGet(t *testing.T, engine *gin.Engine, token, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, req)
	return recorder
}

func seedScopeTask(t *testing.T, repo *execHTTPFakeTaskRepo, id, createdBy string) {
	t.Helper()
	task := &domain.Task{
		ID: id, Name: "scoped-task", SourceType: domain.SourceAlert, SourceID: "a1",
		OperationType: "restart", TargetType: "host", TargetID: "h1", TargetName: "node-1",
		Status: domain.StatusPendingConfirm, RiskLevel: domain.RiskHigh,
		CreatedBy: createdBy, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := repo.Create(context.Background(), task); err != nil {
		t.Fatalf("seed task: %v", err)
	}
}

func TestGetTask_DataScopeDenied(t *testing.T) {
	authz := &fakeExecHTTPAuthorizer{allowed: true}
	base := newExecHTTPFakeTaskRepo()
	repo := &scopedVisibleRepo{execHTTPFakeTaskRepo: base, visible: false}
	seedScopeTask(t, base, "t-scope-1", "someone-else")
	engine, token := newScopedExecutionEngine(t, authz, repo, execHTTPStubScopeResolver{teams: []string{"ops-team"}})

	recorder := execHTTPGet(t, engine, token, "/api/executions/tasks/t-scope-1")
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("out-of-scope detail must be 403, got %d body=%s", recorder.Code, recorder.Body.String())
	}
	env := decodeExecEnvelope(t, recorder.Body.Bytes())
	if env.Code != "PERMISSION_DENIED" {
		t.Fatalf("code = %q, want PERMISSION_DENIED", env.Code)
	}
}

func TestGetTask_DataScopeVisiblePasses(t *testing.T) {
	authz := &fakeExecHTTPAuthorizer{allowed: true}
	base := newExecHTTPFakeTaskRepo()
	repo := &scopedVisibleRepo{execHTTPFakeTaskRepo: base, visible: true}
	seedScopeTask(t, base, "t-scope-2", "someone-else")
	engine, token := newScopedExecutionEngine(t, authz, repo, execHTTPStubScopeResolver{teams: []string{"ops-team"}})

	recorder := execHTTPGet(t, engine, token, "/api/executions/tasks/t-scope-2")
	if recorder.Code != http.StatusOK {
		t.Fatalf("visible detail must pass, got %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestGetTask_NotFoundPrecedesScopeDenial(t *testing.T) {
	authz := &fakeExecHTTPAuthorizer{allowed: true}
	base := newExecHTTPFakeTaskRepo()
	repo := &scopedVisibleRepo{execHTTPFakeTaskRepo: base, visible: false}
	engine, token := newScopedExecutionEngine(t, authz, repo, execHTTPStubScopeResolver{teams: []string{"ops-team"}})

	recorder := execHTTPGet(t, engine, token, "/api/executions/tasks/t-missing")
	if recorder.Code == http.StatusForbidden {
		t.Fatalf("missing task must not collapse into scope denial, body=%s", recorder.Body.String())
	}
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("missing task must be 404, got %d", recorder.Code)
	}
}
