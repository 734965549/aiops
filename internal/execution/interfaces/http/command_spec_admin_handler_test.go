package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	execapp "github.com/734965549/aiops/internal/execution/application"
	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/internal/server"
	"github.com/734965549/aiops/pkg/auth"
	"github.com/734965549/aiops/pkg/config"
	"github.com/gin-gonic/gin"
)

// 批次 L5b 受控脚本库管理面 HTTP 测试：路由存在性、权限码映射、
// 创建强制 disabled、校验错误 400、部分更新与启停端点。

func newSpecAdminHTTPEngine(t *testing.T, authz *fakeExecHTTPAuthorizer) (*gin.Engine, string, *execHTTPFakeSpecRepo) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	jwtMgr, err := auth.NewJWTManager(auth.Options{
		Secret: "execution-http-test-secret-length", Issuer: "aiops-test",
		AccessTTL: time.Hour, RefreshTTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("jwt manager: %v", err)
	}
	token, _, err := jwtMgr.IssueAccess(auth.IssueOptions{UserID: "admin-1", Username: "root"})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}

	specs := &execHTTPFakeSpecRepo{byID: map[string]*domain.CommandSpec{}}
	specSvc := execapp.NewCommandSpecService(specs, execapp.NoopAuditRecorder{})
	handler := NewHandler(nil, nil, specSvc, nil)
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
	return engine, token, specs
}

func specAdminRequest(t *testing.T, engine *gin.Engine, token, method, path, body string) (*httptest.ResponseRecorder, execAPIEnvelope) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w, decodeExecEnvelope(t, w.Body.Bytes())
}

const validSpecCreateBody = `{
	"name": "检查磁盘", "medium_types": ["jumpbox"], "risk_level": "low",
	"command_template": "df -h {mount_point}", "timeout_seconds": 10,
	"argument_schema": {"type":"object","properties":{"mount_point":{"type":"string"}},"required":["mount_point"]}
}`

func TestCreateCommandSpec_HappyPathForcedDisabled(t *testing.T) {
	authz := &fakeExecHTTPAuthorizer{allowed: true}
	engine, token, _ := newSpecAdminHTTPEngine(t, authz)
	w, env := specAdminRequest(t, engine, token, http.MethodPost, "/api/executions/command-specs", validSpecCreateBody)
	if w.Code != http.StatusOK || env.Code != "OK" {
		t.Fatalf("expected ok, got status=%d env=%+v", w.Code, env)
	}
	if authz.last.RequiredPermission != "app:executions:command_specs:create" {
		t.Fatalf("unexpected permission: %q", authz.last.RequiredPermission)
	}
	var data struct {
		CommandSpecID string `json:"command_spec_id"`
		Enabled       bool   `json:"enabled"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data: %v", err)
	}
	if data.Enabled {
		t.Fatalf("create must force enabled=false")
	}
	if !strings.HasPrefix(data.CommandSpecID, "cmd_") {
		t.Fatalf("expected generated id, got %q", data.CommandSpecID)
	}
}

func TestCreateCommandSpec_PermissionDenied(t *testing.T) {
	authz := &fakeExecHTTPAuthorizer{allowed: false}
	engine, token, _ := newSpecAdminHTTPEngine(t, authz)
	w, _ := specAdminRequest(t, engine, token, http.MethodPost, "/api/executions/command-specs", validSpecCreateBody)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", w.Code)
	}
}

func TestCreateCommandSpec_ValidationError(t *testing.T) {
	authz := &fakeExecHTTPAuthorizer{allowed: true}
	engine, token, _ := newSpecAdminHTTPEngine(t, authz)
	// 模板静态文本含管道符——闭集校验必须 400。
	body := `{
		"name": "bad", "medium_types": ["jumpbox"], "risk_level": "low",
		"command_template": "df -h | grep root", "timeout_seconds": 10
	}`
	w, _ := specAdminRequest(t, engine, token, http.MethodPost, "/api/executions/command-specs", body)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestUpdateEnableDisableCommandSpec_RoutesAndPermissions(t *testing.T) {
	authz := &fakeExecHTTPAuthorizer{allowed: true}
	engine, token, _ := newSpecAdminHTTPEngine(t, authz)
	_, env := specAdminRequest(t, engine, token, http.MethodPost, "/api/executions/command-specs", validSpecCreateBody)
	var data struct {
		CommandSpecID string `json:"command_spec_id"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode: %v", err)
	}
	id := data.CommandSpecID

	// PATCH 部分更新。
	w, _ := specAdminRequest(t, engine, token, http.MethodPatch, "/api/executions/command-specs/"+id, `{"description":"updated"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("patch expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	if authz.last.RequiredPermission != "app:executions:command_specs:update" {
		t.Fatalf("patch permission: %q", authz.last.RequiredPermission)
	}

	// enable：update 权限。
	w, _ = specAdminRequest(t, engine, token, http.MethodPost, "/api/executions/command-specs/"+id+"/enable", `{}`)
	if w.Code != http.StatusOK {
		t.Fatalf("enable expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	if authz.last.RequiredPermission != "app:executions:command_specs:update" {
		t.Fatalf("enable permission: %q", authz.last.RequiredPermission)
	}

	// disable：delete 权限（disable 即删除语义）。
	w, env = specAdminRequest(t, engine, token, http.MethodPost, "/api/executions/command-specs/"+id+"/disable", `{}`)
	if w.Code != http.StatusOK {
		t.Fatalf("disable expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	if authz.last.RequiredPermission != "app:executions:command_specs:delete" {
		t.Fatalf("disable permission: %q", authz.last.RequiredPermission)
	}
	var disabled struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.Unmarshal(env.Data, &disabled); err != nil {
		t.Fatalf("decode disable: %v", err)
	}
	if disabled.Enabled {
		t.Fatalf("expected disabled spec")
	}
}
