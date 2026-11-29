// 证据反查端点 HTTP 契约测试（ops/cloud-observability-contract.md §5.4.1）。
package http

import (
	"github.com/gin-gonic/gin"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/734965549/aiops/internal/observability/domain"
)

type httpLinkRepo struct {
	links []*domain.EvidenceLink
}

func (f *httpLinkRepo) Link(context.Context, *domain.EvidenceLink) error { return nil }
func (f *httpLinkRepo) ListBySubject(_ context.Context, subjectType, subjectID string) ([]*domain.EvidenceLink, error) {
	out := []*domain.EvidenceLink{}
	for _, l := range f.links {
		if l.SubjectType == subjectType && l.SubjectID == subjectID {
			out = append(out, l)
		}
	}
	return out, nil
}

type multiEvidenceHTTPRepo struct {
	refs map[string]*domain.EvidenceRef
}

func (r multiEvidenceHTTPRepo) Create(context.Context, *domain.EvidenceRef) error { return nil }
func (r multiEvidenceHTTPRepo) GetByID(_ context.Context, id string) (*domain.EvidenceRef, error) {
	ref, ok := r.refs[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return ref, nil
}

func doListEvidenceLinks(engine *gin.Engine, token, query string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/observability/evidence-links"+query, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w
}

func setupLinksHTTP(t *testing.T, allowed bool) (*gin.Engine, string) {
	repo := multiEvidenceHTTPRepo{refs: map[string]*domain.EvidenceRef{
		"ev-http-1": sampleHTTPEvidence(),
	}}
	engine, token := setupEvidenceHTTPEngine(t, allowed, repo, evidenceHTTPAccess{})
	return engine, token
}

func TestListEvidenceLinks_Unauthenticated(t *testing.T) {
	engine, _ := setupLinksHTTP(t, true)
	w := doListEvidenceLinks(engine, "", "?subject_type=alert&subject_id=al-1")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}

func TestListEvidenceLinks_RBACDenied(t *testing.T) {
	engine, token := setupLinksHTTP(t, false)
	w := doListEvidenceLinks(engine, token, "?subject_type=alert&subject_id=al-1")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestListEvidenceLinks_MissingParams(t *testing.T) {
	engine, token := setupLinksHTTP(t, true)
	w := doListEvidenceLinks(engine, token, "?subject_type=alert")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty subject_id must be 400, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestListEvidenceLinks_HappyPath(t *testing.T) {
	sharedHTTPLinkRepo.links = []*domain.EvidenceLink{
		{EvidenceID: "ev-http-1", SubjectType: "alert", SubjectID: "al-1", Relation: "context"},
	}
	defer func() { sharedHTTPLinkRepo.links = nil }()
	engine, token := setupLinksHTTP(t, true)
	w := doListEvidenceLinks(engine, token, "?subject_type=alert&subject_id=al-1")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var env struct {
		Code string `json:"code"`
		Data struct {
			Items []struct {
				EvidenceID string `json:"evidence_id"`
				Relation   string `json:"relation"`
				Status     string `json:"status"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Code != "OK" || len(env.Data.Items) != 1 {
		t.Fatalf("unexpected response: %s", w.Body.String())
	}
	item := env.Data.Items[0]
	if item.EvidenceID != "ev-http-1" || item.Relation != "context" || item.Status != "ok" {
		t.Fatalf("unexpected item: %+v", item)
	}
	// 反查不返回 payload——详情接口才携带。
	if json.Valid(w.Body.Bytes()) && len(w.Body.Bytes()) > 0 {
		var raw map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &raw)
		data := raw["data"].(map[string]any)
		first := data["items"].([]any)[0].(map[string]any)
		if _, hasPayload := first["payload"]; hasPayload {
			t.Fatal("list endpoint must not return payload")
		}
	}
}

func TestListEvidenceLinks_InvalidSubjectType(t *testing.T) {
	engine, token := setupLinksHTTP(t, true)
	w := doListEvidenceLinks(engine, token, "?subject_type=bogus&subject_id=x")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid subject type must be 400, got %d", w.Code)
	}
}
