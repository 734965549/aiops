package observability

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
)

func TestSnapshotStorePersistsWorkloadResolution(t *testing.T) {
	repo := &captureSnapshotRepository{}
	store := NewSnapshotStore(repo)
	evidence := &aiapp.WorkloadResolutionEvidenceResult{
		Status: aiapp.EvidenceStatusOK, EvidenceID: "ev-w-1", SchemaVersion: aiapp.WorkloadResolutionEvidenceSchemaV1,
		Provider: "huawei_cloud", ResourceID: "res-1", InstanceID: "instance-1", SourceEvidenceID: "ev-pg-1",
		CollectionSource: "cmdb_cluster_network+pod_ip_inventory", CollectedAt: 1700003700, OriginalCount: 1, RetainedCount: 1,
		Limitations: []string{"pod_not_in_inventory"},
		Resolutions: []aiapp.WorkloadResolution{{PID: 7, ClientNetwork: "10.51.12.0/24", Granularity: "workload", WorkloadKind: "Deployment", WorkloadName: "usage"}},
	}
	query := aiapp.PostgresEvidenceQuery{AccountID: "acc-1", Region: "cn-north-4", InstanceID: "instance-1", From: 1700000000, To: 1700003600}
	if err := store.SavePostgresWorkloadResolution(context.Background(), query, evidence); err != nil {
		t.Fatalf("save: %v", err)
	}
	ref := repo.ref
	if ref == nil || ref.EvidenceType != "workload_resolution" || ref.Collector != aiapp.WorkloadResolutionEvidenceSchemaV1 || ref.CloudResourceID != "instance-1" || ref.ResourceID != "res-1" {
		t.Fatalf("evidence ref: %+v", ref)
	}
	if ref.PayloadHash != obsapp.HashPayload(ref.Payload) {
		t.Fatalf("payload hash mismatch")
	}
	var decoded aiapp.WorkloadResolutionEvidenceResult
	if err := json.Unmarshal(ref.Payload, &decoded); err != nil || len(decoded.Resolutions) != 1 || decoded.Resolutions[0].WorkloadName != "usage" || decoded.SourceEvidenceID != "ev-pg-1" {
		t.Fatalf("payload round trip: %+v err=%v", decoded, err)
	}
	if got := ref.Summary["resolution_count"]; got != 1 {
		t.Fatalf("summary: %+v", ref.Summary)
	}
	if strings.Contains(string(ref.Payload), "10.51.12.7") {
		t.Fatalf("payload must only carry the masked network")
	}
	if err := store.SavePostgresWorkloadResolution(context.Background(), query, nil); err == nil {
		t.Fatalf("nil evidence must be rejected")
	}
}
