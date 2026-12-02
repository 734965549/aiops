package application

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeServiceIdentityRegistrationExecutor struct {
	mu         sync.Mutex
	apps       *fakeAppRepo
	resources  *fakeResRepo
	identities *fakeServiceIdentityRepo
}

func (e *fakeServiceIdentityRegistrationExecutor) RegisterAtomic(_ context.Context, input ServiceIdentityRegistrationAtomicInput) (*ServiceIdentityRegistrationAtomicResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range e.identities.rows {
		identity := &e.identities.rows[i]
		if identity.ID != input.IdentityID {
			continue
		}
		if identity.Status == domain.ServiceIdentityStatusRegistered {
			app, appErr := e.apps.GetByID(context.Background(), identity.RegisteredApplicationID)
			resource, resErr := e.resources.GetByID(context.Background(), identity.RegisteredResourceID)
			if appErr != nil || resErr != nil {
				return nil, domain.ErrNotFound
			}
			return &ServiceIdentityRegistrationAtomicResult{Identity: *identity, Application: *app, Resource: *resource, AlreadyRegistered: true}, nil
		}
		var app domain.Application
		if input.ApplicationID != "" {
			loaded, err := e.apps.GetByID(context.Background(), input.ApplicationID)
			if err != nil {
				return nil, err
			}
			app = *loaded
			aliases, err := mergeServiceIdentityAlias(app.ObservabilityServiceNames, input.IdentityName)
			if err != nil {
				return nil, err
			}
			app.ObservabilityServiceNames = aliases
			if err := e.apps.Update(context.Background(), &app); err != nil {
				return nil, err
			}
		} else {
			now := time.Now().UTC()
			app = domain.Application{
				ID: input.NewApplicationID, Name: input.ApplicationName, ObservabilityServiceNames: []string{input.IdentityName},
				CreatedAt: now, UpdatedAt: now,
			}
			if err := e.apps.Create(context.Background(), &app); err != nil {
				return nil, err
			}
		}
		now := time.Now().UTC()
		resource := domain.Resource{
			ID: input.ResourceID, ApplicationID: app.ID, Name: input.ResourceName,
			ResourceType: input.ResourceType, Source: domain.ResourceSourceManual, CreatedAt: now, UpdatedAt: now,
		}
		if err := e.resources.Create(context.Background(), &resource); err != nil {
			return nil, err
		}
		identity.Status = domain.ServiceIdentityStatusRegistered
		identity.RegisteredApplicationID = app.ID
		identity.RegisteredResourceID = resource.ID
		identity.RegisteredBy = input.RegisteredBy
		identity.RegisteredAt = &input.RegisteredAt
		identity.IgnoredBy = ""
		identity.IgnoredAt = nil
		identity.IgnoreReason = ""
		identity.UpdatedAt = now
		return &ServiceIdentityRegistrationAtomicResult{Identity: *identity, Application: app, Resource: resource}, nil
	}
	return nil, domain.ErrNotFound
}

type serviceIdentityServiceFixture struct {
	svc        *ServiceIdentityCandidateService
	apps       *fakeAppRepo
	resources  *fakeResRepo
	identities *fakeServiceIdentityRepo
	candidates *fakeDependencyCandidateRepo
	relations  *fakeRelationRepo
	audit      *captureAssetAudit
}

func newServiceIdentityServiceFixture() *serviceIdentityServiceFixture {
	apps := &fakeAppRepo{apps: map[string]domain.Application{}}
	resources := &fakeResRepo{rows: []domain.Resource{
		{ID: "res-rds", ApplicationID: "cloud-1", Name: "shared-postgres", ResourceType: "rds", CloudResourceType: "rds", SyncStatus: domain.SyncStatusActive},
		{ID: "res-stale-rds", ApplicationID: "cloud-1", Name: "stale-postgres", ResourceType: "rds", CloudResourceType: "rds", SyncStatus: domain.SyncStatusStale},
	}}
	relations := &fakeRelationRepo{}
	candidates := &fakeDependencyCandidateRepo{}
	identities := &fakeServiceIdentityRepo{}
	audit := &captureAssetAudit{}
	topology := NewTopologyService(apps, resources, relations, NoopAuditRecorder{})
	depSvc := NewDependencyCandidateService(apps, resources, relations, candidates, audit, topology)
	executor := &fakeServiceIdentityRegistrationExecutor{apps: apps, resources: resources, identities: identities}
	svc := NewServiceIdentityCandidateService(apps, resources, identities, executor, audit, depSvc)
	return &serviceIdentityServiceFixture{svc: svc, apps: apps, resources: resources, identities: identities, candidates: candidates, relations: relations, audit: audit}
}

func proposedServiceIdentity() domain.ServiceIdentityCandidate {
	now := time.Unix(1700000000, 0).UTC()
	return domain.ServiceIdentityCandidate{
		ID: "ident-1", IdentityName: "jgcloud-usage", Status: domain.ServiceIdentityStatusProposed,
		EvidenceRefs: []domain.ServiceIdentityEvidenceRef{{
			EvidenceID: "ev-1", EvidenceType: "postgres_activity", ObservedAt: now.Unix(),
			TargetResourceID: "res-rds", TargetResourceName: "shared-postgres", DatabaseNames: []string{"orders"}, SessionCount: 2,
		}},
		FirstSeenAt: now, LastSeenAt: now, ObservationCount: 1, CreatedAt: now, UpdatedAt: now,
	}
}

func TestServiceIdentityRegisterCreatesApplicationResourceAndDependencyCandidate(t *testing.T) {
	fx := newServiceIdentityServiceFixture()
	fx.identities.rows = append(fx.identities.rows, proposedServiceIdentity())
	result, err := fx.svc.RegisterCandidate(context.Background(), "ident-1", Actor{UserID: "u-1"}, RegisterServiceIdentityInput{ApplicationName: "usage-service"})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if result.Application.Name != "usage-service" || result.Resource.Name != "jgcloud-usage" || result.CandidatesCreated != 1 || result.CandidatesSkipped != 0 {
		t.Fatalf("unexpected register result: %+v", result)
	}
	if len(result.Application.ObservabilityServiceNames) != 1 || result.Application.ObservabilityServiceNames[0] != "jgcloud-usage" {
		t.Fatalf("identity alias missing: %+v", result.Application)
	}
	identity := fx.identities.rows[0]
	if identity.Status != domain.ServiceIdentityStatusRegistered || identity.RegisteredApplicationID != result.Application.ID || identity.RegisteredResourceID != result.Resource.ID {
		t.Fatalf("identity not materialized: %+v", identity)
	}
	if len(fx.candidates.rows) != 1 || fx.candidates.rows[0].SourceResourceID != result.Resource.ID || fx.candidates.rows[0].TargetResourceID != "res-rds" {
		t.Fatalf("dependency candidate not generated: %+v", fx.candidates.rows)
	}
	if fx.candidates.rows[0].ObservationCount != 1 || fx.candidates.rows[0].EvidenceRefs[0].ApplicationName != "jgcloud-usage" {
		t.Fatalf("evidence was not replayed: %+v", fx.candidates.rows[0])
	}
}

func TestServiceIdentityRegisterExistingApplicationMergesAliasAndRepeatsIdempotently(t *testing.T) {
	fx := newServiceIdentityServiceFixture()
	fx.identities.rows = append(fx.identities.rows, proposedServiceIdentity())
	fx.apps.apps["usage"] = domain.Application{ID: "app-usage", Name: "usage", ObservabilityServiceNames: []string{"usage-web"}}
	input := RegisterServiceIdentityInput{ApplicationID: "app-usage", ResourceName: "usage-worker", ResourceType: "deployment"}
	first, err := fx.svc.RegisterCandidate(context.Background(), "ident-1", Actor{UserID: "u-1"}, input)
	if err != nil {
		t.Fatalf("register existing app: %v", err)
	}
	app, _ := fx.apps.GetByID(context.Background(), "app-usage")
	if len(app.ObservabilityServiceNames) != 2 || app.ObservabilityServiceNames[1] != "jgcloud-usage" || first.Resource.ResourceType != "deployment" {
		t.Fatalf("existing app alias/resource mismatch: app=%+v result=%+v", app, first)
	}
	second, err := fx.svc.RegisterCandidate(context.Background(), "ident-1", Actor{UserID: "u-1"}, input)
	if err != nil {
		t.Fatalf("repeat register: %v", err)
	}
	if second.Application.ID != first.Application.ID || second.Resource.ID != first.Resource.ID || len(fx.candidates.rows) != 1 || len(fx.resources.rows) != 3 {
		t.Fatalf("repeat register must reuse artifacts: first=%+v second=%+v candidates=%+v resources=%d", first, second, fx.candidates.rows, len(fx.resources.rows))
	}
}

func TestServiceIdentityRegisterValidation(t *testing.T) {
	tests := []struct {
		name  string
		input RegisterServiceIdentityInput
	}{
		{"both application fields", RegisterServiceIdentityInput{ApplicationID: "app-1", ApplicationName: "usage"}},
		{"neither application field", RegisterServiceIdentityInput{}},
		{"downstream resource type", RegisterServiceIdentityInput{ApplicationName: "usage", ResourceType: "database"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newServiceIdentityServiceFixture()
			fx.identities.rows = append(fx.identities.rows, proposedServiceIdentity())
			_, err := fx.svc.RegisterCandidate(context.Background(), "ident-1", Actor{}, tt.input)
			if apperr.CodeOf(err) != apperr.CodeInvalidArgument {
				t.Fatalf("expected INVALID_ARGUMENT, got %v", err)
			}
		})
	}

	fx := newServiceIdentityServiceFixture()
	fx.identities.rows = append(fx.identities.rows, proposedServiceIdentity())
	fx.apps.apps["cloud"] = domain.Application{ID: "cloud-account", Name: "cloud"}
	_, err := fx.svc.RegisterCandidate(context.Background(), "ident-1", Actor{}, RegisterServiceIdentityInput{ApplicationID: "cloud-account"})
	if apperr.CodeOf(err) != apperr.CodeInvalidArgument {
		t.Fatalf("cloud target should be INVALID_ARGUMENT, got %v", err)
	}
}

func TestServiceIdentityIgnoreIsIdempotentAndCanRegisterLater(t *testing.T) {
	fx := newServiceIdentityServiceFixture()
	fx.identities.rows = append(fx.identities.rows, proposedServiceIdentity())
	ignored, err := fx.svc.IgnoreCandidate(context.Background(), "ident-1", Actor{UserID: "u-1"}, "generic driver")
	if err != nil || ignored.Status != domain.ServiceIdentityStatusIgnored || ignored.IgnoreReason != "generic driver" {
		t.Fatalf("ignore: %+v err=%v", ignored, err)
	}
	again, err := fx.svc.IgnoreCandidate(context.Background(), "ident-1", Actor{UserID: "u-2"}, "changed")
	if err != nil || again.IgnoredBy != "u-1" || again.IgnoreReason != "generic driver" {
		t.Fatalf("repeat ignore should be stable: %+v err=%v", again, err)
	}
	if _, err := fx.svc.RegisterCandidate(context.Background(), "ident-1", Actor{UserID: "u-3"}, RegisterServiceIdentityInput{ApplicationName: "usage"}); err != nil {
		t.Fatalf("ignored identity should remain registerable: %v", err)
	}
	if fx.identities.rows[0].Status != domain.ServiceIdentityStatusRegistered || fx.identities.rows[0].IgnoreReason != "" {
		t.Fatalf("register should clear ignore state: %+v", fx.identities.rows[0])
	}
	actions := make([]AuditAction, 0)
	for _, row := range fx.audit.rows {
		if row.ResourceType == "service_identity_candidate" {
			actions = append(actions, row.Action)
		}
	}
	joined := strings.Join([]string{string(actions[0]), string(actions[1])}, ",")
	if joined != "ignore,register" {
		t.Fatalf("unexpected service identity audit actions: %+v", actions)
	}
}

func TestServiceIdentityRegistrationSkipsStaleOrManualDependencyTargets(t *testing.T) {
	fx := newServiceIdentityServiceFixture()
	identity := proposedServiceIdentity()
	identity.EvidenceRefs = append(identity.EvidenceRefs,
		domain.ServiceIdentityEvidenceRef{EvidenceID: "ev-stale", EvidenceType: "postgres_activity", ObservedAt: identity.LastSeenAt.Unix(), TargetResourceID: "res-stale-rds", DatabaseNames: []string{"orders"}, SessionCount: 1},
		domain.ServiceIdentityEvidenceRef{EvidenceID: "ev-manual", EvidenceType: "postgres_activity", ObservedAt: identity.LastSeenAt.Unix(), TargetResourceID: "res-rds", DatabaseNames: []string{"orders"}, SessionCount: 1},
	)
	fx.identities.rows = append(fx.identities.rows, identity)
	result, err := fx.svc.RegisterCandidate(context.Background(), "ident-1", Actor{}, RegisterServiceIdentityInput{ApplicationName: "usage"})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if result.CandidatesCreated != 1 || result.CandidatesSkipped != 1 || len(fx.candidates.rows) != 1 {
		t.Fatalf("stale target should be skipped without blocking others: result=%+v candidates=%+v", result, fx.candidates.rows)
	}
	if fx.candidates.rows[0].ObservationCount != 2 {
		t.Fatalf("same target distinct evidence should be merged into one candidate: %+v", fx.candidates.rows[0])
	}
}
