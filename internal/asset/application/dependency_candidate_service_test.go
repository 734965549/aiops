package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

type fakeDependencyCandidateRepo struct {
	rows []domain.DependencyCandidate
}

func (r *fakeDependencyCandidateRepo) Create(_ context.Context, candidate *domain.DependencyCandidate) error {
	for _, row := range r.rows {
		if row.SourceResourceID == candidate.SourceResourceID && row.TargetResourceID == candidate.TargetResourceID && row.RelationType == candidate.RelationType {
			return domain.ErrAlreadyExists
		}
	}
	now := time.Now().UTC()
	candidate.CreatedAt = now
	candidate.UpdatedAt = now
	r.rows = append(r.rows, *candidate)
	return nil
}

func (r *fakeDependencyCandidateRepo) GetByID(_ context.Context, id string) (*domain.DependencyCandidate, error) {
	for _, row := range r.rows {
		if row.ID == id {
			cp := row
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *fakeDependencyCandidateRepo) GetByPair(_ context.Context, sourceID, targetID, relationType string) (*domain.DependencyCandidate, error) {
	for _, row := range r.rows {
		if row.SourceResourceID == sourceID && row.TargetResourceID == targetID && row.RelationType == relationType {
			cp := row
			return &cp, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *fakeDependencyCandidateRepo) Update(_ context.Context, candidate *domain.DependencyCandidate) error {
	for i, row := range r.rows {
		if row.ID == candidate.ID {
			candidate.UpdatedAt = time.Now().UTC()
			r.rows[i] = *candidate
			return nil
		}
	}
	return domain.ErrNotFound
}

func (r *fakeDependencyCandidateRepo) List(_ context.Context, filter domain.DependencyCandidateFilter) ([]domain.DependencyCandidate, int64, error) {
	out := make([]domain.DependencyCandidate, 0)
	for _, row := range r.rows {
		if filter.Status != "" && row.Status != filter.Status {
			continue
		}
		if filter.TargetResourceID != "" && row.TargetResourceID != filter.TargetResourceID {
			continue
		}
		if filter.LastSeenBefore != nil && !row.LastSeenAt.Before(*filter.LastSeenBefore) {
			continue
		}
		out = append(out, row)
	}
	return out, int64(len(out)), nil
}

type captureAssetAudit struct {
	rows []AuditRecord
}

func (r *captureAssetAudit) Record(_ context.Context, rec AuditRecord) error {
	r.rows = append(r.rows, rec)
	return nil
}

func dependencyCandidateFixture() (*DependencyCandidateService, *fakeDependencyCandidateRepo, *fakeRelationRepo) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"payment": {ID: "app-pay", Name: "payment", Environment: "prod", ObservabilityServiceNames: []string{"svc-payment"}},
	}}
	resources := &fakeResRepo{rows: []domain.Resource{
		{ID: "res-service", ApplicationID: "app-pay", Name: "payment-api", ResourceType: "service", SyncStatus: domain.SyncStatusActive},
		{ID: "res-rds", ApplicationID: "cloud-1", Name: "shared-postgres", ResourceType: "rds", CloudResourceType: "rds",
			IntegrationAccountID: "acc-1", CloudResourceID: "cloud-rds-1", Region: "cn-test", Source: domain.ResourceSourceCloudSync, SyncStatus: domain.SyncStatusActive},
	}}
	relations := &fakeRelationRepo{}
	candidates := &fakeDependencyCandidateRepo{}
	topology := NewTopologyService(apps, resources, relations, NoopAuditRecorder{})
	return NewDependencyCandidateService(apps, resources, relations, candidates, NoopAuditRecorder{}, topology), candidates, relations
}

func dependencyInput(evidenceID, appName string) PostgresDependencyEvidenceInput {
	return PostgresDependencyEvidenceInput{
		EvidenceID: evidenceID, AccountID: "acc-1", Region: "cn-test", CloudResourceID: "cloud-rds-1", CollectedAt: 1700000000,
		Sessions: []PostgresDependencySession{{AppName: appName, DatabaseName: "orders"}, {AppName: appName, DatabaseName: "orders"}},
	}
}

func TestDependencyCandidateDiscoveryExactResourceAndRepeatedObservation(t *testing.T) {
	svc, candidates, _ := dependencyCandidateFixture()
	result, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-1", "payment-api"))
	if err != nil || result.CandidatesCreated != 1 || len(candidates.rows) != 1 {
		t.Fatalf("create candidate: result=%+v rows=%+v err=%v", result, candidates.rows, err)
	}
	candidate := candidates.rows[0]
	if candidate.SourceResourceID != "res-service" || candidate.TargetResourceID != "res-rds" || candidate.Confidence != domain.DependencyConfidenceHigh {
		t.Fatalf("unexpected candidate: %+v", candidate)
	}
	if candidate.ObservationCount != 1 || candidate.EvidenceRefs[0].SessionCount != 2 || candidate.EvidenceRefs[0].DatabaseNames[0] != "orders" {
		t.Fatalf("evidence ref not recorded: %+v", candidate)
	}
	input := dependencyInput("ev-1", "payment-api")
	if _, err := svc.RecordPostgresEvidence(context.Background(), input); err != nil {
		t.Fatalf("reobserve same evidence: %v", err)
	}
	if candidates.rows[0].ObservationCount != 1 {
		t.Fatalf("same evidence must not double count: %+v", candidates.rows[0])
	}
}

func TestDependencyCandidateDiscoveryAliasAndApplicationName(t *testing.T) {
	svc, candidates, _ := dependencyCandidateFixture()
	if _, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-alias", "svc-payment")); err != nil {
		t.Fatalf("alias observation: %v", err)
	}
	if len(candidates.rows) != 1 || candidates.rows[0].SourceTypes[0] != domain.DependencySourcePostgresServiceAlias {
		t.Fatalf("alias candidate missing: %+v", candidates.rows)
	}
	candidates.rows = nil
	if _, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-app", "payment")); err != nil {
		t.Fatalf("application observation: %v", err)
	}
	if len(candidates.rows) != 1 || candidates.rows[0].Confidence != domain.DependencyConfidenceMedium {
		t.Fatalf("application-name candidate missing/misclassified: %+v", candidates.rows)
	}
}

func TestDependencyCandidateDiscoverySkipsExistingManualRelation(t *testing.T) {
	svc, candidates, relations := dependencyCandidateFixture()
	relations.rows = append(relations.rows, domain.ResourceRelation{
		ID: "rel-existing", SourceResourceID: "res-service", TargetResourceID: "res-rds",
		RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual,
	})
	result, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-1", "payment-api"))
	if err != nil || result.CandidatesCreated != 0 || len(candidates.rows) != 0 {
		t.Fatalf("manual edge should suppress candidate: result=%+v rows=%+v err=%v", result, candidates.rows, err)
	}
}

func TestDependencyCandidateDiscoveryAmbiguousResourceDoesNotGuess(t *testing.T) {
	svc, candidates, _ := dependencyCandidateFixture()
	resources := svc.resources.(*fakeResRepo)
	resources.rows = append(resources.rows, domain.Resource{ID: "res-service-2", ApplicationID: "app-pay", Name: "payment-api", ResourceType: "service", SyncStatus: domain.SyncStatusActive})
	result, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-ambig", "payment-api"))
	if err != nil {
		t.Fatalf("ambiguous observation should not fail evidence pipeline: %v", err)
	}
	if result.CandidatesCreated != 0 || len(candidates.rows) != 0 {
		t.Fatalf("ambiguous resource must not create candidate: result=%+v rows=%+v", result, candidates.rows)
	}
}

func TestDependencyCandidateDiscoverySkipsAmbiguousOrStaleTarget(t *testing.T) {
	svc, candidates, _ := dependencyCandidateFixture()
	resources := svc.resources.(*fakeResRepo)
	resources.rows = append(resources.rows, domain.Resource{ID: "res-rds-2", ApplicationID: "cloud-1", Name: "shared-postgres-copy", ResourceType: "rds", CloudResourceType: "rds", IntegrationAccountID: "acc-1", CloudResourceID: "cloud-rds-1", Region: "cn-test", Source: domain.ResourceSourceCloudSync, SyncStatus: domain.SyncStatusActive})
	result, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-target-ambig", "payment-api"))
	if err != nil || result.CandidatesCreated != 0 || len(candidates.rows) != 0 {
		t.Fatalf("ambiguous target must not create candidate: result=%+v rows=%+v err=%v", result, candidates.rows, err)
	}

	svc, candidates, _ = dependencyCandidateFixture()
	resources = svc.resources.(*fakeResRepo)
	for i := range resources.rows {
		if resources.rows[i].ID == "res-rds" {
			resources.rows[i].SyncStatus = domain.SyncStatusStale
		}
	}
	result, err = svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-target-stale", "payment-api"))
	if err != nil || result.CandidatesCreated != 0 || len(candidates.rows) != 0 {
		t.Fatalf("stale target must not create candidate: result=%+v rows=%+v err=%v", result, candidates.rows, err)
	}
}

func TestDependencyCandidateRepeatedApplicationEvidencePromotesMedium(t *testing.T) {
	svc, candidates, _ := dependencyCandidateFixture()
	for _, evidenceID := range []string{"ev-1", "ev-2", "ev-3"} {
		if _, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput(evidenceID, "payment")); err != nil {
			t.Fatalf("observe %s: %v", evidenceID, err)
		}
	}
	if len(candidates.rows) != 1 {
		t.Fatalf("expected one idempotent candidate: %+v", candidates.rows)
	}
	candidate := candidates.rows[0]
	if candidate.ObservationCount != 3 || candidate.Confidence != domain.DependencyConfidenceHigh || len(candidate.EvidenceRefs) != 3 {
		t.Fatalf("medium candidate should promote after repeated distinct evidence: %+v", candidate)
	}
}

func TestDependencyCandidateRejectedStillObservesWithoutReopening(t *testing.T) {
	svc, candidates, _ := dependencyCandidateFixture()
	if _, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-1", "payment-api")); err != nil {
		t.Fatalf("observe: %v", err)
	}
	id := candidates.rows[0].ID
	if _, err := svc.RejectCandidate(context.Background(), id, Actor{UserID: "u-1"}, "not owner"); err != nil {
		t.Fatalf("reject: %v", err)
	}
	if _, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-2", "payment-api")); err != nil {
		t.Fatalf("post-reject observe: %v", err)
	}
	candidate := candidates.rows[0]
	if candidate.Status != domain.DependencyCandidateStatusRejected || candidate.ObservationCount != 2 || len(candidate.EvidenceRefs) != 2 {
		t.Fatalf("rejected candidate should keep status while recording evidence: %+v", candidate)
	}
	if _, err := svc.ConfirmCandidate(context.Background(), id, Actor{UserID: "u-1"}); err != nil {
		t.Fatalf("rejected candidate should remain confirmable: %v", err)
	}
}

func TestDependencyCandidateConfirmCreatesManualRelationIdempotently(t *testing.T) {
	svc, candidates, relations := dependencyCandidateFixture()
	if _, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-1", "payment-api")); err != nil {
		t.Fatalf("observe: %v", err)
	}
	candidateID := candidates.rows[0].ID
	first, err := svc.ConfirmCandidate(context.Background(), candidateID, Actor{UserID: "u-1"})
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if first.Candidate.Status != domain.DependencyCandidateStatusConfirmed || first.Relation.Origin != domain.RelationOriginManual || len(relations.rows) != 1 {
		t.Fatalf("confirm result: %+v relations=%+v", first, relations.rows)
	}
	// 人工确认的可信度语义（adr-cmdb-trust-provenance 决策 2）：T4、记操作者、证据随边持久化。
	rel := relations.rows[0]
	if rel.TrustLevel != domain.TrustT4 {
		t.Fatalf("manual confirm must default T4, got %q", rel.TrustLevel)
	}
	if rel.DecidedBy != "u-1" {
		t.Fatalf("manual confirm must record decided_by, got %q", rel.DecidedBy)
	}
	if len(rel.EvidenceRefs) == 0 || rel.EvidenceRefs[0] != "ev-1" {
		t.Fatalf("candidate evidence must persist on relation: %+v", rel.EvidenceRefs)
	}
	if rel.VerifiedAt == nil {
		t.Fatal("verified_at must be set at write time")
	}
	second, err := svc.ConfirmCandidate(context.Background(), candidateID, Actor{UserID: "u-1"})
	if err != nil {
		t.Fatalf("repeat confirm: %v", err)
	}
	if len(relations.rows) != 1 || second.Relation.ID != first.Relation.ID {
		t.Fatalf("repeat confirm should reuse relation: %+v relations=%+v", second, relations.rows)
	}
}

func TestDependencyCandidateRejectIsIdempotent(t *testing.T) {
	svc, candidates, _ := dependencyCandidateFixture()
	if _, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-1", "payment-api")); err != nil {
		t.Fatalf("observe: %v", err)
	}
	id := candidates.rows[0].ID
	first, err := svc.RejectCandidate(context.Background(), id, Actor{UserID: "u-1"}, "shared database")
	if err != nil || first.Status != domain.DependencyCandidateStatusRejected || first.RejectReason != "shared database" {
		t.Fatalf("reject: %+v err=%v", first, err)
	}
	second, err := svc.RejectCandidate(context.Background(), id, Actor{UserID: "u-2"}, "different reason")
	if err != nil || second.RejectedBy != first.RejectedBy || second.RejectReason != first.RejectReason {
		t.Fatalf("repeat reject should be stable: first=%+v second=%+v err=%v", first, second, err)
	}
}

func TestDependencyCandidateLifecycleWritesCandidateAudits(t *testing.T) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{"payment": {ID: "app-pay", Name: "payment", Environment: "prod"}}}
	resources := &fakeResRepo{rows: []domain.Resource{
		{ID: "res-service", ApplicationID: "app-pay", Name: "payment-api", ResourceType: "service", SyncStatus: domain.SyncStatusActive},
		{ID: "res-rds", ApplicationID: "cloud-1", Name: "shared-postgres", ResourceType: "rds", CloudResourceType: "rds", IntegrationAccountID: "acc-1", CloudResourceID: "cloud-rds-1", Region: "cn-test", Source: domain.ResourceSourceCloudSync, SyncStatus: domain.SyncStatusActive},
	}}
	relations := &fakeRelationRepo{}
	candidates := &fakeDependencyCandidateRepo{}
	audit := &captureAssetAudit{}
	topology := NewTopologyService(apps, resources, relations, NoopAuditRecorder{})
	svc := NewDependencyCandidateService(apps, resources, relations, candidates, audit, topology)
	if _, err := svc.RecordPostgresEvidence(context.Background(), dependencyInput("ev-1", "payment-api")); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, err := svc.ConfirmCandidate(context.Background(), candidates.rows[0].ID, Actor{UserID: "u-1"}); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	actions := make([]AuditAction, 0, len(audit.rows))
	for _, row := range audit.rows {
		if row.ResourceType != "dependency_candidate" {
			t.Fatalf("unexpected audit resource type: %+v", row)
		}
		if row.Payload["source_resource_id"] != "res-service" {
			t.Fatalf("audit payload missing resource ids: %+v", row.Payload)
		}
		actions = append(actions, row.Action)
	}
	if len(actions) != 2 || actions[0] != AuditProposeDependencyCandidate || actions[1] != AuditConfirmDependencyCandidate {
		t.Fatalf("unexpected audit actions: %+v", actions)
	}
}
