package application

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

type fakeServiceIdentityRepo struct {
	rows []domain.ServiceIdentityCandidate
}

func (r *fakeServiceIdentityRepo) Create(_ context.Context, candidate *domain.ServiceIdentityCandidate) error {
	for _, row := range r.rows {
		if row.ID == candidate.ID || row.IdentityName == candidate.IdentityName {
			return domain.ErrAlreadyExists
		}
	}
	now := time.Now().UTC()
	candidate.CreatedAt = now
	candidate.UpdatedAt = now
	r.rows = append(r.rows, *candidate)
	return nil
}

func (r *fakeServiceIdentityRepo) GetByID(_ context.Context, id string) (*domain.ServiceIdentityCandidate, error) {
	for _, row := range r.rows {
		if row.ID == id {
			cp := row
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *fakeServiceIdentityRepo) GetByName(_ context.Context, identityName string) (*domain.ServiceIdentityCandidate, error) {
	for _, row := range r.rows {
		if row.IdentityName == identityName {
			cp := row
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *fakeServiceIdentityRepo) Update(_ context.Context, candidate *domain.ServiceIdentityCandidate) error {
	for i, row := range r.rows {
		if row.ID == candidate.ID {
			candidate.UpdatedAt = time.Now().UTC()
			r.rows[i] = *candidate
			return nil
		}
	}
	return domain.ErrNotFound
}

func (r *fakeServiceIdentityRepo) List(_ context.Context, filter domain.ServiceIdentityCandidateFilter) ([]domain.ServiceIdentityCandidate, int64, error) {
	out := make([]domain.ServiceIdentityCandidate, 0)
	for _, row := range r.rows {
		if filter.Status != "" && row.Status != filter.Status {
			continue
		}
		if filter.Keyword != "" && !containsString([]string{row.IdentityName}, filter.Keyword) {
			continue
		}
		out = append(out, row)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].LastSeenAt.Equal(out[j].LastSeenAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].LastSeenAt.After(out[j].LastSeenAt)
	})
	return out, int64(len(out)), nil
}

func serviceIdentityFixture() (*DependencyCandidateService, *fakeServiceIdentityRepo, *fakeDependencyCandidateRepo) {
	svc, candidates, _ := dependencyCandidateFixture()
	identities := &fakeServiceIdentityRepo{}
	svc.SetServiceIdentityCandidateRepository(identities)
	return svc, identities, candidates
}

func TestServiceIdentityCollectedWhenSourceUnresolved(t *testing.T) {
	svc, identities, candidates := serviceIdentityFixture()
	result, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-unknown", "jgcloud-usage"))
	if err != nil {
		t.Fatalf("record evidence: %v", err)
	}
	if result.ServiceIdentitiesCreated != 1 || len(candidates.rows) != 0 || len(identities.rows) != 1 {
		t.Fatalf("unexpected result: %+v identities=%+v candidates=%+v", result, identities.rows, candidates.rows)
	}
	identity := identities.rows[0]
	if identity.IdentityName != "jgcloud-usage" || identity.Status != domain.ServiceIdentityStatusProposed || identity.ObservationCount != 1 {
		t.Fatalf("unexpected identity: %+v", identity)
	}
	if len(identity.EvidenceRefs) != 1 || identity.EvidenceRefs[0].TargetResourceID != "res-rds" || identity.EvidenceRefs[0].TargetResourceName != "shared-postgres" {
		t.Fatalf("target evidence ref missing: %+v", identity.EvidenceRefs)
	}

	if _, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-unknown", "jgcloud-usage")); err != nil {
		t.Fatalf("repeat evidence: %v", err)
	}
	if identities.rows[0].ObservationCount != 1 || len(identities.rows[0].EvidenceRefs) != 1 {
		t.Fatalf("same evidence must not double count: %+v", identities.rows[0])
	}
}

func TestServiceIdentityNotCollectedWhenTargetMissingOrSourceResolved(t *testing.T) {
	svc, identities, candidates := serviceIdentityFixture()
	input := dependencyInput("ev-no-target", "jgcloud-usage")
	input.CloudResourceID = "missing-rds"
	if _, err := svc.RecordPostgresEvidence(context.Background(), input); err != nil {
		t.Fatalf("missing target should stay best-effort: %v", err)
	}
	if len(identities.rows) != 0 {
		t.Fatalf("target-less evidence must not be collected: %+v", identities.rows)
	}

	if _, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-resolved", "payment-api")); err != nil {
		t.Fatalf("resolved evidence: %v", err)
	}
	if len(identities.rows) != 0 || len(candidates.rows) != 1 {
		t.Fatalf("resolved source must use dependency candidate only: identities=%+v candidates=%+v", identities.rows, candidates.rows)
	}
}

func TestServiceIdentityCollectedForCloudContainerOrExcludedInfrastructureMatch(t *testing.T) {
	svc, identities, candidates := serviceIdentityFixture()
	resources := svc.resources.(*fakeResRepo)
	resources.rows = append(resources.rows, domain.Resource{
		ID: "res-cloud-worker", ApplicationID: "cloud-1", Name: "cloud-worker", ResourceType: "service", SyncStatus: domain.SyncStatusActive,
	})
	if _, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-cloud-hit", "cloud-worker")); err != nil {
		t.Fatalf("cloud container evidence: %v", err)
	}
	if len(identities.rows) != 1 || len(candidates.rows) != 0 {
		t.Fatalf("cloud-* match should be collected as identity, not dependency: identities=%+v candidates=%+v", identities.rows, candidates.rows)
	}
}

func TestServiceIdentityMergesMultipleTargetEvidence(t *testing.T) {
	svc, identities, _ := serviceIdentityFixture()
	resources := svc.resources.(*fakeResRepo)
	resources.rows = append(resources.rows, domain.Resource{
		ID: "res-rds-2", ApplicationID: "cloud-1", Name: "second-postgres", ResourceType: "rds", CloudResourceType: "rds",
		IntegrationAccountID: "acc-1", CloudResourceID: "cloud-rds-2", Region: "cn-test", Source: domain.ResourceSourceCloudSync, SyncStatus: domain.SyncStatusActive,
	})
	if _, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-target-1", "jgcloud-usage")); err != nil {
		t.Fatalf("first target: %v", err)
	}
	input := dependencyInput("ev-target-2", "jgcloud-usage")
	input.CloudResourceID = "cloud-rds-2"
	if _, err := svc.RecordPostgresEvidence(context.Background(), input); err != nil {
		t.Fatalf("second target: %v", err)
	}
	if len(identities.rows) != 1 || identities.rows[0].ObservationCount != 2 || len(identities.rows[0].EvidenceRefs) != 2 {
		t.Fatalf("multi-target evidence should merge: %+v", identities.rows)
	}
	targets := []string{identities.rows[0].EvidenceRefs[0].TargetResourceID, identities.rows[0].EvidenceRefs[1].TargetResourceID}
	sort.Strings(targets)
	if targets[0] != "res-rds" || targets[1] != "res-rds-2" {
		t.Fatalf("unexpected target refs: %+v", targets)
	}
}
