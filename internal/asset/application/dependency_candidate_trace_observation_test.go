package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
)

// traceFixture 在候选 fixture 基础上给 RDS 资源配私网 IP（W9c 一等字段），
// trace 观测的目标解析完全依赖该字段精确命中。
func traceFixture() (*DependencyCandidateService, *fakeDependencyCandidateRepo, *fakeRelationRepo) {
	svc, candidates, relations := dependencyCandidateFixture()
	resources := svc.resources.(*fakeResRepo)
	for i := range resources.rows {
		if resources.rows[i].ID == "res-rds" {
			resources.rows[i].PrivateIP = "192.168.1.10"
		}
	}
	return svc, candidates, relations
}

func traceObservationInput() ObservedTraceDependencyInput {
	return ObservedTraceDependencyInput{
		AccountID: "acc-1", ServiceName: "svc-payment", DBSystem: "postgresql",
		ServerAddress: "192.168.1.10", ServerPort: "5432",
		EvidenceID: "ev-trace-1", ObservedAt: 1700000000,
	}
}

func TestRecordObservedTraceDependencyCreatesT3Candidate(t *testing.T) {
	svc, candidates, _ := traceFixture()
	created, err := svc.RecordObservedTraceDependency(context.Background(), traceObservationInput())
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
	if len(row.SourceTypes) != 1 || row.SourceTypes[0] != domain.DependencySourceTraceServerAddress {
		t.Fatalf("source type must be trace_server_address: %+v", row.SourceTypes)
	}
	if !domain.IsDependencySourceT3(row.SourceTypes[0]) {
		t.Fatal("trace_server_address must classify as T3")
	}
	if row.Confidence != domain.DependencyConfidenceHigh || row.Status != domain.DependencyCandidateStatusProposed {
		t.Fatalf("T3 observation yields high-confidence proposed: %+v", row)
	}
	if len(row.EvidenceRefs) != 1 || row.EvidenceRefs[0].EvidenceID != "ev-trace-1" || row.EvidenceRefs[0].EvidenceType != "traces" {
		t.Fatalf("evidence ref wrong: %+v", row.EvidenceRefs)
	}
}

func TestRecordObservedTraceDependencyHostnameSkipped(t *testing.T) {
	svc, candidates, _ := traceFixture()
	input := traceObservationInput()
	input.ServerAddress = "pg.internal.example.com" // hostname 形式 v1 不解析
	created, err := svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil || created || len(candidates.rows) != 0 {
		t.Fatalf("hostname server.address must skip: created=%v err=%v", created, err)
	}
}

func TestRecordObservedTraceDependencyUnknownServiceSkipped(t *testing.T) {
	svc, candidates, _ := traceFixture()
	input := traceObservationInput()
	input.ServiceName = "svc-unknown"
	created, err := svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil || created || len(candidates.rows) != 0 {
		t.Fatalf("unverified service name must not resolve: created=%v err=%v", created, err)
	}
}

func TestRecordObservedTraceDependencyIPMismatchSkipped(t *testing.T) {
	svc, candidates, _ := traceFixture()
	input := traceObservationInput()
	input.ServerAddress = "10.0.0.99" // 无 CMDB 私网 IP 命中
	created, err := svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil || created || len(candidates.rows) != 0 {
		t.Fatalf("unmatched IP must skip: created=%v err=%v", created, err)
	}
}

func TestRecordObservedTraceDependencyAmbiguousIPSkipped(t *testing.T) {
	svc, candidates, _ := traceFixture()
	resources := svc.resources.(*fakeResRepo)
	// 同 IP 第二资源——唯一性破坏必须跳过（不猜测）。
	resources.rows = append(resources.rows, domain.Resource{
		ID: "res-rds-shadow", ApplicationID: "cloud-1", Name: "shadow-pg", ResourceType: "rds", CloudResourceType: "rds",
		IntegrationAccountID: "acc-1", Region: "cn-test", Source: domain.ResourceSourceCloudSync,
		SyncStatus: domain.SyncStatusActive, PrivateIP: "192.168.1.10",
	})
	created, err := svc.RecordObservedTraceDependency(context.Background(), traceObservationInput())
	if err != nil || created || len(candidates.rows) != 0 {
		t.Fatalf("ambiguous IP must skip: created=%v err=%v rows=%+v", created, err, candidates.rows)
	}
}

func TestRecordObservedTraceDependencyIdempotentMerge(t *testing.T) {
	svc, candidates, _ := traceFixture()
	input := traceObservationInput()
	if _, err := svc.RecordObservedTraceDependency(context.Background(), input); err != nil {
		t.Fatalf("first observation: %v", err)
	}
	input.EvidenceID = "ev-trace-2"
	created, err := svc.RecordObservedTraceDependency(context.Background(), input)
	if err != nil {
		t.Fatalf("second observation: %v", err)
	}
	if created || len(candidates.rows) != 1 {
		t.Fatalf("second observation must merge: %+v", candidates.rows)
	}
	if len(candidates.rows[0].EvidenceRefs) != 2 {
		t.Fatalf("evidence refs merge: %+v", candidates.rows[0].EvidenceRefs)
	}
}

func TestRecordObservedTraceDependencyStaleTargetSkipped(t *testing.T) {
	svc, candidates, _ := traceFixture()
	resources := svc.resources.(*fakeResRepo)
	for i := range resources.rows {
		if resources.rows[i].ID == "res-rds" {
			resources.rows[i].SyncStatus = domain.SyncStatusStale
		}
	}
	created, err := svc.RecordObservedTraceDependency(context.Background(), traceObservationInput())
	if err != nil || created || len(candidates.rows) != 0 {
		t.Fatalf("stale target must skip: created=%v err=%v", created, err)
	}
}
