package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
)

func networkObservationInput() ObservedNetworkDependencyInput {
	return ObservedNetworkDependencyInput{
		SourceResourceID: "res-service", TargetCloudResourceID: "cloud-rds-1",
		AccountID: "acc-1", Region: "cn-test", EvidenceID: "ev-net-1", ObservedAt: 1700000000, SessionCount: 3,
	}
}

func TestRecordObservedNetworkDependencyCreatesT3Candidate(t *testing.T) {
	svc, candidates, _ := dependencyCandidateFixture()
	created, err := svc.RecordObservedNetworkDependency(context.Background(), networkObservationInput())
	if err != nil || !created {
		t.Fatalf("first observation must create candidate: created=%v err=%v", created, err)
	}
	if len(candidates.rows) != 1 {
		t.Fatalf("expect one candidate: %+v", candidates.rows)
	}
	row := candidates.rows[0]
	if row.SourceResourceID != "res-service" || row.TargetResourceID != "res-rds" {
		t.Fatalf("candidate pair wrong: %+v", row)
	}
	if len(row.SourceTypes) != 1 || row.SourceTypes[0] != domain.DependencySourceClientIPExactMatch {
		t.Fatalf("source type must be client_ip_exact_match: %+v", row.SourceTypes)
	}
	if !domain.IsDependencySourceT3(row.SourceTypes[0]) {
		t.Fatalf("client_ip_exact_match must classify as T3")
	}
	if row.Confidence != domain.DependencyConfidenceHigh || row.Status != domain.DependencyCandidateStatusProposed {
		t.Fatalf("T3 observation yields high-confidence proposed candidate: %+v", row)
	}
	if len(row.EvidenceRefs) != 1 || row.EvidenceRefs[0].EvidenceID != "ev-net-1" {
		t.Fatalf("evidence ref must point at snapshot: %+v", row.EvidenceRefs)
	}
}

func TestRecordObservedNetworkDependencyIdempotentMerge(t *testing.T) {
	svc, candidates, _ := dependencyCandidateFixture()
	input := networkObservationInput()
	if _, err := svc.RecordObservedNetworkDependency(context.Background(), input); err != nil {
		t.Fatalf("first observation: %v", err)
	}
	input.EvidenceID = "ev-net-2"
	created, err := svc.RecordObservedNetworkDependency(context.Background(), input)
	if err != nil {
		t.Fatalf("second observation: %v", err)
	}
	if created {
		t.Fatalf("second observation must update not create")
	}
	if len(candidates.rows) != 1 {
		t.Fatalf("still one candidate: %+v", candidates.rows)
	}
	row := candidates.rows[0]
	if len(row.EvidenceRefs) != 2 || row.ObservationCount < 2 {
		t.Fatalf("evidence refs merge and count increments: %+v", row)
	}
}

func TestRecordObservedNetworkDependencySkipsManualEdge(t *testing.T) {
	svc, candidates, relations := dependencyCandidateFixture()
	relations.rows = append(relations.rows, domain.ResourceRelation{
		ID: "rel-manual", SourceResourceID: "res-service", TargetResourceID: "res-rds",
		RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual,
	})
	created, err := svc.RecordObservedNetworkDependency(context.Background(), networkObservationInput())
	if err != nil || created || len(candidates.rows) != 0 {
		t.Fatalf("manual edge already covers dependency: created=%v err=%v rows=%+v", created, err, candidates.rows)
	}
}

func TestRecordObservedNetworkDependencyRejectsBlankInput(t *testing.T) {
	svc, candidates, _ := dependencyCandidateFixture()
	input := networkObservationInput()
	input.EvidenceID = ""
	created, err := svc.RecordObservedNetworkDependency(context.Background(), input)
	if err != nil || created || len(candidates.rows) != 0 {
		t.Fatalf("blank evidence id must skip: created=%v err=%v", created, err)
	}
}
