package http

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	inspectionapp "github.com/734965549/aiops/internal/inspection/application"
	"github.com/734965549/aiops/internal/inspection/domain"
	"github.com/734965549/aiops/internal/server"
	"github.com/734965549/aiops/pkg/auth"
	"github.com/734965549/aiops/pkg/config"
	"github.com/gin-gonic/gin"
)

type recLinkRepo struct {
	rec     *domain.Recommendation
	updates int
}

func (r *recLinkRepo) CreateBatch(context.Context, []domain.Recommendation) error { return nil }
func (r *recLinkRepo) ListByRunID(context.Context, string) ([]domain.Recommendation, error) {
	return nil, nil
}
func (r *recLinkRepo) ListByFindingID(context.Context, string) ([]domain.Recommendation, error) {
	return nil, nil
}
func (r *recLinkRepo) GetByID(_ context.Context, id string) (*domain.Recommendation, error) {
	if r.rec == nil || r.rec.RecommendationID != id {
		return nil, domain.ErrNotFound
	}
	cp := *r.rec
	return &cp, nil
}
func (r *recLinkRepo) Update(_ context.Context, rec *domain.Recommendation) error {
	cp := *rec
	r.rec = &cp
	r.updates++
	return nil
}

type fakeRefValidator struct {
	runbooks map[string]bool
	docs     map[string]bool
}

func (f fakeRefValidator) RunbookTemplateExists(context.Context, string) (bool, error) {
	return true, nil
}
func (f fakeRefValidator) KnowledgeDocumentExists(context.Context, string) (bool, error) {
	return true, nil
}

func setupRecommendationHTTP(t *testing.T) (*gin.Engine, string, *recLinkRepo, *fakeHTTPAuthorizer) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	authz := &fakeHTTPAuthorizer{allowed: true}
	recRepo := &recLinkRepo{rec: &domain.Recommendation{
		RecommendationID: "rec-test", FindingID: "fnd-test", RunID: "run-test",
		Title: "CPU trend solution", Status: domain.RecommendationOpen, RiskLevel: domain.RiskMedium,
	}}
	policyRepo := &memPolicyRepo{items: map[string]*domain.InspectionPolicy{}}
	runRepo := &memRunRepo{items: map[string]*domain.InspectionRun{}}
	findingRepo := memFindingRepo{items: map[string]*domain.InspectionFinding{}}
	policySvc := inspectionapp.NewPolicyService(policyRepo, nil, nil)
	runSvc := inspectionapp.NewRunService(policyRepo, runRepo, findingRepo, recRepo, nil, nil, nil, nil, nil, nil, nil)
	recSvc := inspectionapp.NewRecommendationService(recRepo, nil, nil)
	recSvc.SetReferenceValidator(fakeRefValidator{})
	handler := NewHandler(policySvc, runSvc, recSvc)
	registrar := NewRegistrar(handler, authz)
	jwtMgr, err := auth.NewJWTManager(auth.Options{
		Secret: "inspection-http-test-secret-with-length", Issuer: "aiops-test",
		AccessTTL: time.Hour, RefreshTTL: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := jwtMgr.IssueAccess(auth.IssueOptions{UserID: "user-1", Username: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		App: config.AppConfig{Env: "dev"}, Server: config.ServerConfig{Port: 8080},
		Auth: config.AuthConfig{JWTSecret: "inspection-http-test-secret-with-length"},
	}
	engine := server.NewEngine(server.Options{
		Cfg: cfg, Authenticator: auth.NewJWTAuthenticator(jwtMgr),
		Registrars: []server.RouteRegistrar{registrar}, StartedAt: time.Now(),
	})
	return engine, token, recRepo, authz
}

func doRecRequest(engine http.Handler, token, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w
}

func TestUpdateRecommendationLinksAndEffect(t *testing.T) {
	engine, token, repo, authz := setupRecommendationHTTP(t)
	w := doRecRequest(engine, token, http.MethodPut, "/api/inspections/recommendations/rec-test/links",
		`{"runbook_template_id":"rb-1","knowledge_document_id":"doc-1"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("links status=%d body=%s", w.Code, w.Body.String())
	}
	if authz.last.Resource != "inspections" || authz.last.Action != "write" {
		t.Fatalf("unexpected authz: %+v", authz.last)
	}
	if repo.rec.RunbookTemplateID != "rb-1" || repo.rec.KnowledgeDocumentID != "doc-1" {
		t.Fatalf("links not persisted: %+v", repo.rec)
	}
	// open 状态不能直接写效果。
	w = doRecRequest(engine, token, http.MethodPost, "/api/inspections/recommendations/rec-test/effect", `{"status":"effective"}`)
	if w.Code != http.StatusPreconditionFailed {
		t.Fatalf("open effect status=%d body=%s", w.Code, w.Body.String())
	}
	// 先采纳再回写效果。
	if w = doRecRequest(engine, token, http.MethodPost, "/api/inspections/recommendations/rec-test/accept", ``); w.Code != http.StatusOK {
		t.Fatalf("accept status=%d body=%s", w.Code, w.Body.String())
	}
	w = doRecRequest(engine, token, http.MethodPost, "/api/inspections/recommendations/rec-test/effect",
		`{"status":"effective","note":"curve flat after tuning"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("effect status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Code string                          `json:"code"`
		Data inspectionapp.RecommendationDTO `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Code != "OK" || resp.Data.EffectStatus != "effective" || resp.Data.EffectNote != "curve flat after tuning" ||
		resp.Data.RunbookTemplateID != "rb-1" || resp.Data.KnowledgeDocumentID != "doc-1" {
		t.Fatalf("unexpected effect response: %s", w.Body.String())
	}
}

func TestRecommendationLinksForbidden(t *testing.T) {
	engine, token, _, _ := setupRecommendationHTTP(t)
	engine2, token2, _, authz2 := setupRecommendationHTTPForbidden(t)
	_ = engine
	_ = token
	w := doRecRequest(engine2, token2, http.MethodPut, "/api/inspections/recommendations/rec-test/links", `{"runbook_template_id":"rb-1"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d body=%s", w.Code, w.Body.String())
	}
	_ = authz2
}

func setupRecommendationHTTPForbidden(t *testing.T) (*gin.Engine, string, *recLinkRepo, *fakeHTTPAuthorizer) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	authz := &fakeHTTPAuthorizer{allowed: false}
	recRepo := &recLinkRepo{rec: &domain.Recommendation{RecommendationID: "rec-test", Title: "t"}}
	policyRepo := &memPolicyRepo{items: map[string]*domain.InspectionPolicy{}}
	runRepo := &memRunRepo{items: map[string]*domain.InspectionRun{}}
	findingRepo := memFindingRepo{items: map[string]*domain.InspectionFinding{}}
	policySvc := inspectionapp.NewPolicyService(policyRepo, nil, nil)
	runSvc := inspectionapp.NewRunService(policyRepo, runRepo, findingRepo, recRepo, nil, nil, nil, nil, nil, nil, nil)
	recSvc := inspectionapp.NewRecommendationService(recRepo, nil, nil)
	handler := NewHandler(policySvc, runSvc, recSvc)
	registrar := NewRegistrar(handler, authz)
	jwtMgr, err := auth.NewJWTManager(auth.Options{Secret: "inspection-http-test-secret-with-length", Issuer: "aiops-test", AccessTTL: time.Hour, RefreshTTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := jwtMgr.IssueAccess(auth.IssueOptions{UserID: "user-1", Username: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{App: config.AppConfig{Env: "dev"}, Server: config.ServerConfig{Port: 8080}, Auth: config.AuthConfig{JWTSecret: "inspection-http-test-secret-with-length"}}
	engine := server.NewEngine(server.Options{Cfg: cfg, Authenticator: auth.NewJWTAuthenticator(jwtMgr), Registrars: []server.RouteRegistrar{registrar}, StartedAt: time.Now()})
	return engine, token, recRepo, authz
}
