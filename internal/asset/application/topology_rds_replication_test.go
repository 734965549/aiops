package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
)

// 步骤 14.1：RDS 主从关系派生（primary_instance_id → depends_on，从库 → 主库）。
func rdsReplicationResources() []domain.Resource {
	base := func(id, cloudID, role, primary string) domain.Resource {
		labels := map[string]string{"rds_instance_role": role}
		if primary != "" {
			labels["primary_instance_id"] = primary
		}
		return domain.Resource{
			ID: id, ApplicationID: "app-1", Name: id, Source: domain.ResourceSourceCloudSync,
			IntegrationAccountID: "acc-1", Region: "cn-south-1", CloudResourceType: "rds",
			CloudResourceID: cloudID, SyncStatus: "active", Labels: labels,
		}
	}
	return []domain.Resource{
		base("res-primary", "rds-primary", "ha", ""),
		base("res-replica-1", "rds-replica-1", "replica", "rds-primary"),
		base("res-replica-2", "rds-replica-2", "replica", "rds-primary"),
		base("res-single", "rds-single", "single", ""),
	}
}

func TestDeriveCloudRelationsRDSReplicaToPrimary(t *testing.T) {
	result := deriveCloudRelations(rdsReplicationResources())
	if len(result.relations) != 2 {
		t.Fatalf("expected two replica->primary relations, got %+v", result.relations)
	}
	for _, rel := range result.relations {
		if rel.SourceResourceID != "res-replica-1" && rel.SourceResourceID != "res-replica-2" {
			t.Fatalf("unexpected source: %+v", rel)
		}
		if rel.TargetResourceID != "res-primary" {
			t.Fatalf("target = %q, want res-primary", rel.TargetResourceID)
		}
		if rel.RelationType != domain.RelationDependsOn || rel.Origin != domain.RelationOriginCloudSync {
			t.Fatalf("unexpected relation type/origin: %+v", rel)
		}
	}
	if len(result.unresolved) != 0 {
		t.Fatalf("unexpected unresolved: %+v", result.unresolved)
	}
}

func TestDeriveCloudRelationsRDSReplicaMissingPrimaryCountsUnresolved(t *testing.T) {
	resources := []domain.Resource{{
		ID: "res-orphan", ApplicationID: "app-1", Name: "orphan", Source: domain.ResourceSourceCloudSync,
		IntegrationAccountID: "acc-1", Region: "cn-south-1", CloudResourceType: "rds",
		CloudResourceID: "rds-orphan", SyncStatus: "active",
		Labels: map[string]string{"rds_instance_role": "replica", "primary_instance_id": "rds-missing"},
	}}
	result := deriveCloudRelations(resources)
	if len(result.relations) != 0 {
		t.Fatalf("missing primary must not produce relation, got %+v", result.relations)
	}
	if len(result.unresolved) != 1 || result.unresolved[0] != "res-orphan" {
		t.Fatalf("expected unresolved count for missing primary, got %+v", result.unresolved)
	}
}

func TestDeriveCloudRelationsRDSReplicaDeduplicatesRepeatedRows(t *testing.T) {
	resources := rdsReplicationResources()
	// 重复行（例如查询期重复投影）不应产生重复边。
	resources = append(resources, resources[1])
	result := deriveCloudRelations(resources)
	if len(result.relations) != 2 {
		t.Fatalf("repeated rows must not duplicate relations, got %+v", result.relations)
	}
}

func TestWeaveFieldMatchRDSReplicaToPrimary(t *testing.T) {
	resources := rdsReplicationResources()
	var replica, primary, single domain.Resource
	for _, row := range resources {
		switch row.ID {
		case "res-replica-1":
			replica = row
		case "res-primary":
			primary = row
		case "res-single":
			single = row
		}
	}
	check := func(source, target domain.Resource, relationType string) domain.WeaveVerdict {
		return domain.WeaveFieldMatchValidator{}.Check(domain.WeaveValidationContext{
			Proposal: domain.WeaveEdgeProposal{SourceResourceID: source.ID, TargetResourceID: target.ID, RelationType: relationType},
			Source:   &source, Target: &target,
		})
	}
	if verdict := check(replica, primary, domain.RelationDependsOn); verdict.Strength != domain.WeaveVerdictVerified {
		t.Fatalf("replica->primary should be verified by primary_instance_id, got %+v", verdict)
	}
	if verdict := check(primary, replica, domain.RelationDependsOn); verdict.Strength != domain.WeaveVerdictNone {
		t.Fatalf("primary->replica must not be verified, got %+v", verdict)
	}
	if verdict := check(single, primary, domain.RelationDependsOn); verdict.Strength != domain.WeaveVerdictNone {
		t.Fatalf("single->primary must not be verified, got %+v", verdict)
	}
}

func TestRootTopologyPrefersDerivedCloudSyncOverAIWeave(t *testing.T) {
	resources := &fakeResRepo{rows: rdsReplicationResources()}
	relations := &fakeRelationRepo{rows: []domain.ResourceRelation{{
		ID: "weave-1", SourceResourceID: "res-replica-1", TargetResourceID: "res-primary",
		RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIWeave, TrustLevel: domain.TrustT0,
	}}}
	svc := NewTopologyService(&fakeAppRepo{apps: map[string]domain.Application{}}, resources, relations, NoopAuditRecorder{})
	topo, err := svc.GetTopology(context.Background(), TopologyQuery{RootResourceID: "res-primary", Depth: 1, Direction: "both"})
	if err != nil {
		t.Fatalf("root topology: %v", err)
	}
	found := 0
	for _, edge := range topo.Edges {
		if edge.RelationType != domain.RelationDependsOn {
			continue
		}
		found++
		if edge.Origin != domain.RelationOriginCloudSync || edge.TrustLevel != domain.TrustT3 {
			t.Fatalf("derived cloud_sync edge must take precedence over ai_weave: %+v", edge)
		}
	}
	if found != 2 {
		t.Fatalf("expected two replica->primary edges, got %d (%+v)", found, topo.Edges)
	}
}
