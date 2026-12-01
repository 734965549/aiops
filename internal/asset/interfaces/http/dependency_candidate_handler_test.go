package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	assetdomain "github.com/734965549/aiops/internal/asset/domain"
)

type assetHTTPTestCandidateRepo struct{}

func (r *assetHTTPTestCandidateRepo) Create(context.Context, *assetdomain.DependencyCandidate) error {
	return nil
}
func (r *assetHTTPTestCandidateRepo) GetByID(context.Context, string) (*assetdomain.DependencyCandidate, error) {
	return nil, assetdomain.ErrNotFound
}
func (r *assetHTTPTestCandidateRepo) GetByPair(context.Context, string, string, string) (*assetdomain.DependencyCandidate, error) {
	return nil, assetdomain.ErrNotFound
}
func (r *assetHTTPTestCandidateRepo) Update(context.Context, *assetdomain.DependencyCandidate) error {
	return nil
}
func (r *assetHTTPTestCandidateRepo) List(context.Context, assetdomain.DependencyCandidateFilter) ([]assetdomain.DependencyCandidate, int64, error) {
	return []assetdomain.DependencyCandidate{}, 0, nil
}

func TestDependencyCandidatesListSuccessAndValidation(t *testing.T) {
	engine, token, _, _ := newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: true})
	req := httptest.NewRequest(http.MethodGet, "/api/assets/dependency-candidates?application_id=app-1&page=1&page_size=10", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/assets/dependency-candidates", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("validation status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestDependencyCandidatesAuthAndConfirmNotFound(t *testing.T) {
	engine, _, _, _ := newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: true})
	req := httptest.NewRequest(http.MethodGet, "/api/assets/dependency-candidates?application_id=app-1", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status=%d body=%s", w.Code, w.Body.String())
	}

	engine, token, _, _ := newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: true})
	req = httptest.NewRequest(http.MethodPost, "/api/assets/dependency-candidates/cand-missing/confirm", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("confirm status=%d body=%s", w.Code, w.Body.String())
	}

	engine, token, _, _ = newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: false})
	req = httptest.NewRequest(http.MethodPost, "/api/assets/dependency-candidates/cand-missing/reject", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("reject forbidden status=%d body=%s", w.Code, w.Body.String())
	}
}
