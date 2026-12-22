package asset

import (
	"context"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	assetapp "github.com/734965549/aiops/internal/asset/application"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeCMDBTopologyReader struct {
	result *assetapp.CMDBTopologyEvidenceResult
	err    error
	gotQ   assetapp.CMDBTopologyEvidenceQuery
}

func (f *fakeCMDBTopologyReader) GetCMDBTopologyEvidence(_ context.Context, _ string, q assetapp.CMDBTopologyEvidenceQuery) (*assetapp.CMDBTopologyEvidenceResult, error) {
	f.gotQ = q
	return f.result, f.err
}

func TestCMDBTopologyAdapterMapping(t *testing.T) {
	reader := &fakeCMDBTopologyReader{result: &assetapp.CMDBTopologyEvidenceResult{
		Status: assetapp.CMDBTopologyEvidenceStatusOK, AnchorResourceID: "res-ecs",
		Nodes: []assetapp.CMDBTopologyEvidenceNode{{ResourceID: "res-ecs", Name: "ecs-api", Anchor: true}},
		Edges: []assetapp.CMDBTopologyEvidenceEdge{{
			EdgeID: "rel-1", SourceResourceID: "res-ecs", SourceName: "ecs-api",
			TargetResourceID: "res-rds", TargetName: "billing-rds",
			RelationType: "depends_on", Origin: "ai_weave", TrustLevel: "T1",
			EvidenceRefs: []string{"ev-obs-1"}, AIRunID: "weave-run-1",
		}},
		ExcludedHypothesisEdges: 1,
	}}
	adapter := NewCMDBTopologyAdapter(reader)
	out, err := adapter.Get(context.Background(), "u-1", aiapp.CMDBTopologyQuery{
		ResourceID: "res-ecs", CloudResourceID: "ecs-cloud-1", AccountID: "acc-1",
		Region: "cn-south-1", CloudResourceType: "ecs", MaxNodes: 10, MaxEdges: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != aiapp.EvidenceStatusOK || len(out.Edges) != 1 || out.Edges[0].AIRunID != "weave-run-1" ||
		out.Edges[0].TrustLevel != "T1" || len(out.Edges[0].EvidenceRefs) != 1 {
		t.Fatalf("mapping broken: %+v", out)
	}
	if reader.gotQ.CloudResourceID != "ecs-cloud-1" || reader.gotQ.AccountID != "acc-1" || reader.gotQ.MaxNodes != 10 {
		t.Fatalf("query passthrough broken: %+v", reader.gotQ)
	}
}

func TestCMDBTopologyAdapterStatusAndPermissionMapping(t *testing.T) {
	adapter := NewCMDBTopologyAdapter(&fakeCMDBTopologyReader{result: &assetapp.CMDBTopologyEvidenceResult{
		Status: assetapp.CMDBTopologyEvidenceStatusUnregistered,
	}})
	out, err := adapter.Get(context.Background(), "u-1", aiapp.CMDBTopologyQuery{CloudResourceID: "missing", AccountID: "acc-1"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != aiapp.EvidenceStatusSkipped || out.Reason != "unregistered" {
		t.Fatalf("skipped mapping broken: %+v", out)
	}
	denied := NewCMDBTopologyAdapter(&fakeCMDBTopologyReader{err: apperr.New(apperr.CodePermissionDenied, "no access")})
	out, err = denied.Get(context.Background(), "u-1", aiapp.CMDBTopologyQuery{ResourceID: "res-1"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != aiapp.EvidenceStatusPermissionDenied || out.Reason != "data_scope_denied" {
		t.Fatalf("permission mapping broken: %+v", out)
	}
}
