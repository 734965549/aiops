package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

func cmdbTopologyTestFixture() (*AssetService, *fakeResRepo, *fakeRelationRepo, *fakeResourceAuthz) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"billing": {ID: "app-billing", Name: "billing"},
	}}
	resources := &fakeResRepo{rows: []domain.Resource{
		{
			ID: "res-ecs", ApplicationID: "app-billing", Name: "ecs-api", ResourceType: "host",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1",
			Region: "cn-south-1", CloudResourceType: "ecs", CloudResourceID: "ecs-cloud-1",
			Labels: map[string]string{"vpc_id": "vpc-cloud-1"},
		},
		{
			ID: "res-rds", ApplicationID: "app-billing", Name: "ecs-rds", ResourceType: "database",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1",
			Region: "cn-south-1", CloudResourceType: "rds", CloudResourceID: "rds-cloud-1",
		},
		{
			ID: "res-vpc", ApplicationID: "cloud-acc-1", Name: "prod-vpc", ResourceType: "network",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1",
			Region: "cn-south-1", CloudResourceType: "vpc", CloudResourceID: "vpc-cloud-1",
		},
		{
			ID: "res-zombie", ApplicationID: "app-billing", Name: "ecs-zombie", ResourceType: "database",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1",
			Region: "cn-south-1", CloudResourceType: "rds", CloudResourceID: "rds-cloud-2",
		},
	}}
	confidence := 0.72
	relations := &fakeRelationRepo{rows: []domain.ResourceRelation{
		{
			ID: "rel-ai", SourceResourceID: "res-ecs", TargetResourceID: "res-rds",
			RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIWeave,
			TrustLevel: domain.TrustT1, EvidenceRefs: []string{"ev-obs-1"},
			AIRunID: "weave-run-1", Confidence: &confidence, ReasoningSummary: "metric co-occurrence",
		},
		{
			ID: "rel-hyp", SourceResourceID: "res-ecs", TargetResourceID: "res-zombie",
			RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIWeave,
			TrustLevel: domain.TrustT0, AIRunID: "weave-run-2",
		},
	}}
	authz := &fakeResourceAuthz{allowed: true}
	svc := NewAssetService(apps, resources, nil, nil, nil, nil, relations)
	svc.SetDataScope(authz, &fakeAccountScope{ownerTeam: "sre"})
	return svc, resources, relations, authz
}

func TestGetCMDBTopologyEvidenceFiltersHypothesisAndKeepsProvenance(t *testing.T) {
	svc, _, _, _ := cmdbTopologyTestFixture()
	out, err := svc.GetCMDBTopologyEvidence(context.Background(), "u-1", CMDBTopologyEvidenceQuery{
		ResourceID: "res-ecs",
	})
	if err != nil {
		t.Fatalf("get cmdb topology: %v", err)
	}
	if out.Status != CMDBTopologyEvidenceStatusOK || out.AnchorResourceID != "res-ecs" {
		t.Fatalf("unexpected result: %+v", out)
	}
	if out.ExcludedHypothesisEdges != 1 {
		t.Fatalf("hypothesis edge must be excluded: %+v", out)
	}
	var aiEdge, derivedEdge *CMDBTopologyEvidenceEdge
	for i := range out.Edges {
		edge := &out.Edges[i]
		if edge.TrustLevel == domain.TrustT0 || edge.TargetResourceID == "res-zombie" {
			t.Fatalf("T0 hypothesis edge must not enter evidence: %+v", edge)
		}
		switch {
		case edge.Origin == domain.RelationOriginAIWeave:
			aiEdge = edge
		case edge.Origin == domain.RelationOriginCloudSync:
			derivedEdge = edge
		}
	}
	if aiEdge == nil {
		t.Fatalf("AI weave edge missing: %+v", out.Edges)
	}
	if aiEdge.TrustLevel != domain.TrustT1 || aiEdge.AIRunID != "weave-run-1" ||
		len(aiEdge.EvidenceRefs) != 1 || aiEdge.EvidenceRefs[0] != "ev-obs-1" {
		t.Fatalf("weave provenance missing: %+v", aiEdge)
	}
	if derivedEdge == nil || derivedEdge.RelationType != domain.RelationLocatedIn || derivedEdge.TrustLevel != domain.TrustT3 {
		t.Fatalf("derived cloud relation missing: %+v", out.Edges)
	}
	if !containsLimitation(out.Limitations, "cmdb_topology_hypothesis_excluded") {
		t.Fatalf("hypothesis exclusion limitation missing: %+v", out.Limitations)
	}
}

func TestGetCMDBTopologyEvidenceSkipsDeniedNeighborAndReportsScope(t *testing.T) {
	svc, resources, relations, authz := cmdbTopologyTestFixture()
	relations.rows = []domain.ResourceRelation{{
		ID: "rel-cross", SourceResourceID: "res-ecs", TargetResourceID: "res-denied",
		RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual,
	}}
	resources.rows = append(resources.rows, domain.Resource{
		ID: "res-denied", ApplicationID: "cloud-acc-1", Name: "denied-rds",
		Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-1",
		Region: "cn-north-4", CloudResourceType: "rds", CloudResourceID: "rds-denied",
	})
	authz.denyRegions = map[string]bool{"cn-north-4": true}
	resources.rows[0].Labels = nil
	out, err := svc.GetCMDBTopologyEvidence(context.Background(), "u-1", CMDBTopologyEvidenceQuery{ResourceID: "res-ecs"})
	if err != nil {
		t.Fatalf("get cmdb topology: %v", err)
	}
	if len(out.Nodes) != 1 || out.Nodes[0].ResourceID != "res-ecs" {
		t.Fatalf("denied neighbor must be omitted: %+v", out.Nodes)
	}
	if len(out.Edges) != 0 {
		t.Fatalf("edge to denied neighbor must be omitted: %+v", out.Edges)
	}
	if !containsLimitation(out.Limitations, "cmdb_topology_some_resources_skipped_by_data_scope") {
		t.Fatalf("data scope limitation missing: %+v", out.Limitations)
	}
}

func TestGetCMDBTopologyEvidenceResolutionAndPermission(t *testing.T) {
	svc, _, _, authz := cmdbTopologyTestFixture()
	missing, err := svc.GetCMDBTopologyEvidence(context.Background(), "u-1", CMDBTopologyEvidenceQuery{
		CloudResourceID: "rds-not-found", AccountID: "acc-1", Region: "cn-south-1", CloudResourceType: "rds",
	})
	if err != nil {
		t.Fatalf("unregistered: %v", err)
	}
	if missing.Status != CMDBTopologyEvidenceStatusUnregistered || !containsLimitation(missing.Limitations, "cmdb_resource_unregistered") {
		t.Fatalf("unexpected unregistered result: %+v", missing)
	}
	app, err := svc.GetCMDBTopologyEvidence(context.Background(), "u-1", CMDBTopologyEvidenceQuery{ApplicationID: "app-billing"})
	if err != nil {
		t.Fatalf("application anchor: %v", err)
	}
	if app.Status != CMDBTopologyEvidenceStatusOK || app.AnchorApplicationID != "app-billing" || len(app.Nodes) == 0 {
		t.Fatalf("unexpected application anchor result: %+v", app)
	}
	authz.allowed = false
	_, err = svc.GetCMDBTopologyEvidence(context.Background(), "u-1", CMDBTopologyEvidenceQuery{ResourceID: "res-ecs"})
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("expected permission denied, got %v", err)
	}
}

func containsLimitation(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
