package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
)

type assetHTTPAutomationBatchRepo struct {
	rows []assetdomain.ServiceIdentityAutomationBatch
}

func (r *assetHTTPAutomationBatchRepo) Create(_ context.Context, batch *assetdomain.ServiceIdentityAutomationBatch) error {
	r.rows = append(r.rows, *batch)
	return nil
}
func (r *assetHTTPAutomationBatchRepo) GetByID(_ context.Context, id string) (*assetdomain.ServiceIdentityAutomationBatch, error) {
	for i := range r.rows {
		if r.rows[i].ID == id {
			cp := r.rows[i]
			return &cp, nil
		}
	}
	return nil, assetdomain.ErrNotFound
}
func (r *assetHTTPAutomationBatchRepo) Update(_ context.Context, batch *assetdomain.ServiceIdentityAutomationBatch) error {
	for i := range r.rows {
		if r.rows[i].ID == batch.ID {
			r.rows[i] = *batch
			return nil
		}
	}
	return assetdomain.ErrNotFound
}
func (r *assetHTTPAutomationBatchRepo) List(_ context.Context, limit, offset int) ([]assetdomain.ServiceIdentityAutomationBatch, int64, error) {
	if offset >= len(r.rows) {
		return nil, int64(len(r.rows)), nil
	}
	end := offset + limit
	if end > len(r.rows) || limit <= 0 {
		end = len(r.rows)
	}
	return append([]assetdomain.ServiceIdentityAutomationBatch(nil), r.rows[offset:end]...), int64(len(r.rows)), nil
}
func (r *assetHTTPAutomationBatchRepo) GetLatestByIdentity(_ context.Context, identityID string) (*assetdomain.ServiceIdentityAutomationBatch, error) {
	for i := len(r.rows) - 1; i >= 0; i-- {
		if r.rows[i].IdentityID == identityID {
			cp := r.rows[i]
			return &cp, nil
		}
	}
	return nil, assetdomain.ErrNotFound
}

type assetHTTPAutomationVerifier struct{}

func (assetHTTPAutomationVerifier) VerifyServiceName(context.Context, string) (*assetapp.ServiceIdentityIndependentEvidence, error) {
	return &assetapp.ServiceIdentityIndependentEvidence{Source: "signoz_service_name", Matched: true, ServiceName: "jgcloud-usage", EvidenceID: "sig-ev"}, nil
}

type assetHTTPAutomationJudge struct{}

func (assetHTTPAutomationJudge) JudgeServiceIdentity(context.Context, assetapp.ServiceIdentityJudgeInput) []assetapp.ServiceIdentityModelRawJudgment {
	raw := `{"decision":"accept","confidence":0.91,"reason":"双证据一致","cited_evidence_ids":["ev-1","ev-2"]}`
	return []assetapp.ServiceIdentityModelRawJudgment{{ProviderID: "p1", Raw: raw}, {ProviderID: "p2", Raw: raw}}
}

type assetHTTPAutomationRollback struct{}

func (assetHTTPAutomationRollback) RollbackAtomic(_ context.Context, batchID, userID string, at time.Time) (*assetdomain.ServiceIdentityAutomationBatch, error) {
	return &assetdomain.ServiceIdentityAutomationBatch{ID: batchID, IdentityID: "ident-1", IdentityName: "jgcloud-usage", Status: assetdomain.ServiceIdentityAutomationRolledBack, RolledBackBy: userID, RolledBackAt: &at}, nil
}

func TestServiceIdentityAutomationEndpoints(t *testing.T) {
	engine, token, _, _ := newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: true})
	req := httptest.NewRequest(http.MethodPost, "/api/assets/service-identity-candidates/ident-1/auto-evaluate", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"auto_registered":true`) {
		t.Fatalf("auto evaluate status=%d body=%s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/assets/service-identity-automation-batches?page=1&page_size=10", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "jgcloud-usage") {
		t.Fatalf("list batches status=%d body=%s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/assets/service-identity-automation-batches/batch-1/rollback", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "rolled_back") {
		t.Fatalf("rollback status=%d body=%s", w.Code, w.Body.String())
	}
}
