package persistence

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/google/uuid"
)

func TestDependencyCandidateRepository_IntegrationRoundTripAndList(t *testing.T) {
	db := openAssetTestPostgres(t)
	ctx := context.Background()
	appRepo := NewApplicationRepository(db)
	resRepo := NewResourceRepository(db)
	repo := NewDependencyCandidateRepository(db)
	appID := uuid.NewString()
	sourceID := uuid.NewString()
	targetID := uuid.NewString()
	candidateID := uuid.NewString()
	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM asset_dependency_candidate WHERE candidate_id = ?", candidateID).Error
		deleteTestApplications(t, db, appID)
	})
	if err := appRepo.Create(ctx, &domain.Application{ID: appID, Name: "candidate-app", Environment: "test"}); err != nil {
		t.Fatalf("create app: %v", err)
	}
	for _, res := range []domain.Resource{
		{ID: sourceID, ApplicationID: appID, Name: "usage-api", ResourceType: "service"},
		{ID: targetID, ApplicationID: appID, Name: "shared-rds", ResourceType: "rds"},
	} {
		if err := resRepo.Create(ctx, &res); err != nil {
			t.Fatalf("create resource: %v", err)
		}
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	candidate := &domain.DependencyCandidate{
		ID: candidateID, SourceResourceID: sourceID, TargetResourceID: targetID, RelationType: domain.RelationDependsOn,
		Status: domain.DependencyCandidateStatusProposed, Confidence: domain.DependencyConfidenceHigh,
		EvidenceRefs: []domain.DependencyEvidenceRef{{EvidenceID: "ev-1", EvidenceType: "postgres_activity", ObservedAt: now.Unix(), ApplicationName: "usage-api", DatabaseNames: []string{"appdb"}, SessionCount: 2}},
		FirstSeenAt:  now, LastSeenAt: now, ObservationCount: 1, SourceTypes: []string{domain.DependencySourcePostgresResourceName},
	}
	if err := repo.Create(ctx, candidate); err != nil {
		t.Fatalf("create candidate: %v", err)
	}
	loaded, err := repo.GetByPair(ctx, sourceID, targetID, domain.RelationDependsOn)
	if err != nil {
		t.Fatalf("get by pair: %v", err)
	}
	if loaded.ID != candidateID || len(loaded.EvidenceRefs) != 1 || loaded.EvidenceRefs[0].DatabaseNames[0] != "appdb" || loaded.SourceTypes[0] != domain.DependencySourcePostgresResourceName {
		t.Fatalf("round trip mismatch: %+v", loaded)
	}
	loaded.Status = domain.DependencyCandidateStatusConfirmed
	loaded.ConfirmedRelationID = "rel-1"
	loaded.ConfirmedBy = "user-1"
	confirmedAt := now.Add(time.Minute)
	loaded.ConfirmedAt = &confirmedAt
	if err := repo.Update(ctx, loaded); err != nil {
		t.Fatalf("update candidate: %v", err)
	}
	rows, total, err := repo.List(ctx, domain.DependencyCandidateFilter{ApplicationID: appID, Status: domain.DependencyCandidateStatusConfirmed, Limit: 10})
	if err != nil || total != 1 || len(rows) != 1 || rows[0].ConfirmedRelationID != "rel-1" {
		t.Fatalf("list mismatch: rows=%+v total=%d err=%v", rows, total, err)
	}
}
