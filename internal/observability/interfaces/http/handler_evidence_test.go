// 证据详情端点 HTTP 契约测试（ops/cloud-observability-contract.md §5.5）。
package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/internal/observability/domain"
	obsprovider "github.com/734965549/aiops/internal/observability/infrastructure/provider"
	"github.com/734965549/aiops/internal/server"
	"github.com/734965549/aiops/pkg/auth"
	"github.com/734965549/aiops/pkg/config"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/gin-gonic/gin"
)

type evidenceHTTPRepo struct {
	ref *domain.EvidenceRef
	err error
}

func (r evidenceHTTPRepo) Create(context.Context, *domain.EvidenceRef) error { return nil }
func (r evidenceHTTPRepo) GetByID(_ context.Context, _ string) (*domain.EvidenceRef, error) {
	return r.ref, r.err
}

type evidenceHTTPScopePort struct {
	scope *obsapp.AccountScopeSnapshot
	err   error
}

func (p evidenceHTTPScopePort) ResolveAccountScope(context.Context, string) (*obsapp.AccountScopeSnapshot, error) {
	return p.scope, p.err
}

type evidenceHTTPAccess struct {
	err error
}

func (a evidenceHTTPAccess) AuthorizeEvidenceAccess(context.Context, string, *obsapp.AccountScopeSnapshot) error {
	return a.err
}

func sampleHTTPEvidence() *domain.EvidenceRef {
	collected := time.Unix(1710003601, 0).UTC()
	start := time.Unix(1710000000, 0).UTC()
	end := time.Unix(1710003600, 0).UTC()
	return &domain.EvidenceRef{
		EvidenceID:   "ev-http-1",
		AccountID:    "acc-test",
		EvidenceType: "metrics",
		Provider:     "huawei_cloud",
		QueryType:    "metrics",
		Status:       "ok",
		Summary:      map[string]any{"series_count": 1},
		Payload:      json.RawMessage(`{"metrics":[{"metric":"cpu_util"}]}`),
		PayloadHash:  "hash",
		WindowStart:  &start,
		WindowEnd:    &end,
		CollectedAt:  &collected,
	}
}

// sharedHTTPLinkRepo 跨测试共享的关联仓储 fake；每个用例自行重置 saved。
var sharedHTTPLinkRepo = &httpLinkRepo{}

func setupEvidenceHTTPEngine(t *testing.T, allowed bool, repo domain.EvidenceRepository, access evidenceHTTPAccess) (*gin.Engine, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	authz := &fakeHTTPAuthorizer{allowed: allowed}
	queries := obsapp.NewQueryService(stubAccountPort{}, obsprovider.DefaultFakeRegistry(), nil, nil)
	detail := obsapp.NewEvidenceDetailService(
		repo,
		evidenceHTTPScopePort{scope: &obsapp.AccountScopeSnapshot{AccountID: "acc-test", OwnerTeam: "sre"}},
		access,
		nil,
	)
	detail.SetEvidenceLinks(sharedHTTPLinkRepo)
	registrar := NewRegistrar(NewHandler(queries, detail), authz)

	jwtMgr, err := auth.NewJWTManager(auth.Options{
		Secret:     "observability-http-test-secret-with-length",
		Issuer:     "aiops-test",
		AccessTTL:  time.Hour,
		RefreshTTL: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := jwtMgr.IssueAccess(auth.IssueOptions{UserID: "user-1", Username: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		App:    config.AppConfig{Env: "dev"},
		Server: config.ServerConfig{Port: 8080},
		Auth:   config.AuthConfig{JWTSecret: "observability-http-test-secret-with-length"},
	}
	engine := server.NewEngine(server.Options{
		Cfg: cfg, Authenticator: auth.NewJWTAuthenticator(jwtMgr),
		Registrars: []server.RouteRegistrar{registrar}, StartedAt: time.Now(),
	})
	return engine, token
}

func doGetEvidence(engine *gin.Engine, token, id string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/observability/evidence/"+id, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w
}

func TestGetEvidence_OK(t *testing.T) {
	engine, token := setupEvidenceHTTPEngine(t, true, evidenceHTTPRepo{ref: sampleHTTPEvidence()}, evidenceHTTPAccess{})
	w := doGetEvidence(engine, token, "ev-http-1")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code string                `json:"code"`
		Data obsapp.EvidenceDetail `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Code != "OK" || env.Data.EvidenceID != "ev-http-1" || env.Data.CollectedAt != 1710003601 {
		t.Fatalf("unexpected payload: %+v", env)
	}
	if len(env.Data.Payload) == 0 {
		t.Fatal("payload snapshot should be present")
	}
}

func TestGetEvidence_NotFound(t *testing.T) {
	engine, token := setupEvidenceHTTPEngine(t, true, evidenceHTTPRepo{err: domain.ErrNotFound}, evidenceHTTPAccess{})
	w := doGetEvidence(engine, token, "ev-missing")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestGetEvidence_ForbiddenByRBAC(t *testing.T) {
	engine, token := setupEvidenceHTTPEngine(t, false, evidenceHTTPRepo{ref: sampleHTTPEvidence()}, evidenceHTTPAccess{})
	w := doGetEvidence(engine, token, "ev-http-1")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestGetEvidence_Unauthorized(t *testing.T) {
	engine, _ := setupEvidenceHTTPEngine(t, true, evidenceHTTPRepo{ref: sampleHTTPEvidence()}, evidenceHTTPAccess{})
	w := doGetEvidence(engine, "", "ev-http-1")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestGetEvidence_DataScopeDenied(t *testing.T) {
	denied := evidenceHTTPAccess{err: errEvidenceDenied()}
	engine, token := setupEvidenceHTTPEngine(t, true, evidenceHTTPRepo{ref: sampleHTTPEvidence()}, denied)
	w := doGetEvidence(engine, token, "ev-http-1")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Code != "PERMISSION_DENIED" {
		t.Fatalf("expected PERMISSION_DENIED body code, got %s", env.Code)
	}
}

func errEvidenceDenied() error {
	return apperr.New(apperr.CodePermissionDenied, "no access to integration account for evidence")
}
