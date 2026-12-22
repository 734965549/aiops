package observability

import (
	"context"
	"encoding/json"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
)

func TestSnapshotStorePersistsCMDBTopologyPayload(t *testing.T) {
	repo := &captureSnapshotRepository{}
	store := NewSnapshotStore(repo)
	confidence := 0.7
	evidence := &aiapp.CMDBTopologyResult{
		SchemaVersion: aiapp.CMDBTopologyEvidenceSchemaV1, EvidenceID: "ev-cmdb-1",
		Status: aiapp.EvidenceStatusOK, AnchorResourceID: "res-ecs", CollectedAt: 1700003700,
		Nodes: []aiapp.CMDBTopologyNode{{ResourceID: "res-ecs", Name: "ecs-api", Anchor: true}},
		Edges: []aiapp.CMDBTopologyEdge{{
			SourceResourceID: "res-ecs", TargetResourceID: "res-rds", RelationType: "depends_on",
			Origin: "ai_weave", TrustLevel: "T1", EvidenceRefs: []string{"ev-obs-1"},
			AIRunID: "weave-run-1", Confidence: &confidence,
		}},
		ExcludedHypothesisEdges: 1,
	}
	query := aiapp.CMDBTopologyQuery{
		ResourceID: "res-ecs", CloudResourceID: "ecs-cloud-1", AccountID: "acc-1",
		Region: "cn-south-1", CloudResourceType: "ecs", ApplicationID: "app-1",
	}
	if err := store.SaveCMDBTopology(context.Background(), query, evidence); err != nil {
		t.Fatalf("save cmdb topology snapshot: %v", err)
	}
	ref := repo.ref
	if ref == nil || ref.EvidenceType != aiapp.EvidenceTypeCMDBTopology ||
		ref.ResourceID != "res-ecs" || ref.AccountID != "acc-1" ||
		ref.Collector != aiapp.CMDBTopologyEvidenceSchemaV1 {
		t.Fatalf("unexpected cmdb topology ref: %+v", ref)
	}
	if ref.PayloadHash != obsapp.HashPayload(ref.Payload) {
		t.Fatal("cmdb topology payload hash mismatch")
	}
	var decoded aiapp.CMDBTopologyResult
	if err := json.Unmarshal(ref.Payload, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Edges) != 1 || decoded.Edges[0].AIRunID != "weave-run-1" || decoded.ExcludedHypothesisEdges != 1 {
		t.Fatalf("unexpected payload: %+v", decoded)
	}
}
