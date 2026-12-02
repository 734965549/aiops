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

type assetHTTPTestIdentityRepo struct {
	rows []assetdomain.ServiceIdentityCandidate
}

func newAssetHTTPTestIdentityRepo() *assetHTTPTestIdentityRepo {
	now := time.Unix(1700000000, 0).UTC()
	return &assetHTTPTestIdentityRepo{rows: []assetdomain.ServiceIdentityCandidate{{
		ID: "ident-1", IdentityName: "jgcloud-usage", Status: assetdomain.ServiceIdentityStatusProposed,
		EvidenceRefs: []assetdomain.ServiceIdentityEvidenceRef{
			{EvidenceID: "ev-1", EvidenceType: "postgres_activity", ObservedAt: now.Unix(), TargetResourceID: "res-rds", TargetResourceName: "postgres"},
			{EvidenceID: "ev-2", EvidenceType: "postgres_activity", ObservedAt: now.Unix(), TargetResourceID: "res-rds", TargetResourceName: "postgres"},
		},
		FirstSeenAt: now, LastSeenAt: now, ObservationCount: 2, CreatedAt: now, UpdatedAt: now,
	}}}
}

func (r *assetHTTPTestIdentityRepo) Create(_ context.Context, candidate *assetdomain.ServiceIdentityCandidate) error {
	r.rows = append(r.rows, *candidate)
	return nil
}
func (r *assetHTTPTestIdentityRepo) GetByID(_ context.Context, id string) (*assetdomain.ServiceIdentityCandidate, error) {
	for _, row := range r.rows {
		if row.ID == id {
			cp := row
			return &cp, nil
		}
	}
	return nil, assetdomain.ErrNotFound
}
func (r *assetHTTPTestIdentityRepo) GetByName(_ context.Context, name string) (*assetdomain.ServiceIdentityCandidate, error) {
	for _, row := range r.rows {
		if row.IdentityName == name {
			cp := row
			return &cp, nil
		}
	}
	return nil, assetdomain.ErrNotFound
}
func (r *assetHTTPTestIdentityRepo) Update(_ context.Context, candidate *assetdomain.ServiceIdentityCandidate) error {
	for i := range r.rows {
		if r.rows[i].ID == candidate.ID {
			r.rows[i] = *candidate
			return nil
		}
	}
	return assetdomain.ErrNotFound
}
func (r *assetHTTPTestIdentityRepo) List(_ context.Context, filter assetdomain.ServiceIdentityCandidateFilter) ([]assetdomain.ServiceIdentityCandidate, int64, error) {
	out := make([]assetdomain.ServiceIdentityCandidate, 0)
	for _, row := range r.rows {
		if filter.Status == "" || row.Status == filter.Status {
			out = append(out, row)
		}
	}
	return out, int64(len(out)), nil
}

type assetHTTPTestIdentityExecutor struct {
	apps       *assetHTTPTestAppRepo
	resources  *assetHTTPTestResRepo
	identities *assetHTTPTestIdentityRepo
}

func (e *assetHTTPTestIdentityExecutor) RegisterAtomic(_ context.Context, input assetapp.ServiceIdentityRegistrationAtomicInput) (*assetapp.ServiceIdentityRegistrationAtomicResult, error) {
	identity, err := e.identities.GetByID(context.Background(), input.IdentityID)
	if err != nil {
		return nil, err
	}
	app := assetdomain.Application{ID: input.NewApplicationID, Name: input.ApplicationName, ObservabilityServiceNames: []string{input.IdentityName}}
	if input.ApplicationID != "" {
		loaded, err := e.apps.GetByID(context.Background(), input.ApplicationID)
		if err != nil {
			return nil, err
		}
		app = *loaded
		app.ObservabilityServiceNames = append(app.ObservabilityServiceNames, input.IdentityName)
		_ = e.apps.Update(context.Background(), &app)
	} else if err := e.apps.Create(context.Background(), &app); err != nil {
		return nil, err
	}
	resource := assetdomain.Resource{ID: input.ResourceID, ApplicationID: app.ID, Name: input.ResourceName, ResourceType: input.ResourceType, Source: assetdomain.ResourceSourceManual}
	if err := e.resources.Create(context.Background(), &resource); err != nil {
		return nil, err
	}
	identity.Status = assetdomain.ServiceIdentityStatusRegistered
	identity.RegisteredApplicationID = app.ID
	identity.RegisteredResourceID = resource.ID
	identity.RegisteredBy = input.RegisteredBy
	identity.RegisteredAt = &input.RegisteredAt
	identity.UpdatedAt = time.Now().UTC()
	if err := e.identities.Update(context.Background(), identity); err != nil {
		return nil, err
	}
	return &assetapp.ServiceIdentityRegistrationAtomicResult{Identity: *identity, Application: app, Resource: resource}, nil
}

func TestServiceIdentityCandidatesListAndAuth(t *testing.T) {
	engine, token, _, _ := newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: true})
	req := httptest.NewRequest(http.MethodGet, "/api/assets/service-identity-candidates?status=proposed&page=1&page_size=10", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "jgcloud-usage") {
		t.Fatalf("list status=%d body=%s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/assets/service-identity-candidates", nil)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status=%d body=%s", w.Code, w.Body.String())
	}

	engine, token, _, _ = newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: false})
	req = httptest.NewRequest(http.MethodGet, "/api/assets/service-identity-candidates", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("forbidden status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestServiceIdentityRegisterSuccessValidationAndNotFound(t *testing.T) {
	engine, token, _, _ := newAssetHTTPEngine(t, &fakeAssetHTTPAuthorizer{allowed: true})
	req := httptest.NewRequest(http.MethodPost, "/api/assets/service-identity-candidates/ident-missing/register", strings.NewReader(`{"application_name":"usage"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing status=%d body=%s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/assets/service-identity-candidates/ident-1/register", strings.NewReader(`{"application_id":"app-1","application_name":"usage"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid status=%d body=%s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/assets/service-identity-candidates/ident-1/register", strings.NewReader(`{"application_name":"usage"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "candidates_created") {
		t.Fatalf("register status=%d body=%s", w.Code, w.Body.String())
	}
}
