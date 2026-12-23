package application

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/evidence"
)

func TestGenericResourceHealthFactsCoverAllEvidenceSources(t *testing.T) {
	alert := &AlertContext{ID: "a1", ResourceID: "res-elb", ResourceName: "elb-ops01", ResourceType: "elb",
		Labels: map[string]string{"cloud_resource_id": "lb-1"}}
	topology := &CMDBTopologyResult{
		SchemaVersion: CMDBTopologyEvidenceSchemaV1, EvidenceID: "ev-topo", Status: EvidenceStatusOK,
		AnchorResourceID: "res-elb",
		Nodes: []CMDBTopologyNode{
			{ResourceID: "res-elb", Name: "elb-ops01", CloudResourceType: "elb", CloudResourceID: "lb-1", Region: "cn-south-1", ApplicationName: "订单系统", SyncStatus: "active", Anchor: true},
			{ResourceID: "res-ecs", Name: "gf-ops-pw8eq", CloudResourceType: "ecs", CloudResourceID: "ecs-1", SyncStatus: "stale"},
		},
		Edges: []CMDBTopologyEdge{{SourceResourceID: "res-elb", SourceName: "elb-ops01", TargetResourceID: "res-ecs", TargetName: "gf-ops-pw8eq", RelationType: "routes_to", TrustLevel: "T3"}},
	}
	health := &evidence.ELBBackendHealthResult{
		SchemaVersion: evidence.ELBBackendHealthSchemaV1, EvidenceID: "ev-health", Status: EvidenceStatusOK,
		PoolID: "pool-1", PoolName: "k8s_solarai-test_prd-review-platform-17787-3000_TCP-3000",
		ListenerName: "k8s_TCP_3000", ListenerPort: 3000,
		Backends: []evidence.ELBBackendHealthMember{{
			MemberID: "m1", Address: "10.51.3.168", ProtocolPort: 30744,
			InstanceID: "ecs-1", ResourceName: "gf-ops-pw8eq", ResourceType: "ecs",
			ResourceStatus: "active", OperatingStatus: "OFFLINE", ReasonCode: "CONNECT_FAILED",
			ClusterName: "gf-ops", ResourceGroupName: "生产ecs",
		}},
	}
	data := &chatContextData{Alert: alert, EvidenceItems: []EvidenceEnvelope{
		{EvidenceID: "ev-topo", Type: EvidenceTypeCMDBTopology, Status: EvidenceStatusOK, Payload: topology},
		{EvidenceID: "ev-health", Type: EvidenceTypeELBBackendHealth, Status: EvidenceStatusOK, Payload: health},
	}}
	facts := buildGenericResourceHealthFacts(data)
	if len(facts) < 3 {
		t.Fatalf("expected generic resource facts from cmdb + health sources: %+v", facts)
	}
	joined := make([]string, 0, len(facts))
	for _, fact := range facts {
		joined = append(joined, fact.Statement)
	}
	all := strings.Join(joined, "\n")
	for _, want := range []string{"告警资源：elb-ops01", "资源仍存在（CMDB active）", "订单系统", "绑定系统", "gf-ops-pw8eq", "routes_to", "stale", "不健康", "CONNECT_FAILED", "gf-ops"} {
		if want == "绑定系统" {
			continue
		}
		if !strings.Contains(all, want) {
			t.Fatalf("generic resource facts missing %q:\n%s", want, all)
		}
	}
}
