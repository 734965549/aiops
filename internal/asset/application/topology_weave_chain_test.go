package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
)

// 链式证据（ECS→bandwidth 经 EIP）在编织产出与生命周期重验两条路径都应升 verified/T3。
func TestWeaveProductionChainEvidenceVerified(t *testing.T) {
	model := &fakeWeaveModelPort{available: true, respond: func(_, _ string) (WeaveModelResult, error) {
		return WeaveModelResult{
			Content: weaveEdgesJSON(`{"source":"ecs-1","target":"bw-1","type":"depends_on","confidence":0.8,"reasoning":"经 EIP 绑定带宽"}`),
			Tokens:  100, ProviderID: "p-1", Model: "test-model",
		}, nil
	}}
	fx := newWeaveTestFixture(model, 40, 20)
	fx.resources.rows = []domain.Resource{
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "ecs-cloud-1", map[string]string{"private_ip": "10.0.0.5"}),
		weaveTestCloudResource("eip-1", "acc-1", "cn-north-4", "eip", "eip-cloud-1", map[string]string{"private_ip": "10.0.0.5", "bandwidth_id": "bw-cloud-1"}),
		weaveTestCloudResource("bw-1", "acc-1", "cn-north-4", "bandwidth", "bw-cloud-1", nil),
	}

	run := fx.runWeaveSync(context.Background())
	if run.Status != domain.WeaveRunStatusSuccess || run.EdgesVerified != 1 || run.EdgesHypothesis != 0 {
		t.Fatalf("run = %+v, want success with exactly 1 verified edge", run)
	}
	if len(fx.relations.rows) != 1 {
		t.Fatalf("expected 1 persisted chain edge, got %+v", fx.relations.rows)
	}
	edge := fx.relations.rows[0]
	if edge.SourceResourceID != "ecs-1" || edge.TargetResourceID != "bw-1" ||
		edge.RelationType != domain.RelationDependsOn || edge.TrustLevel != domain.TrustT3 {
		t.Fatalf("chain edge wrong: %+v", edge)
	}
}

func TestWeaveLifecycleChainEvidenceUpgradesT0(t *testing.T) {
	f := newWeaveLifecycleFixture()
	f.resources.rows = append(f.resources.rows,
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "ecs-cloud-1", map[string]string{"private_ip": "10.0.0.5"}),
		weaveTestCloudResource("eip-1", "acc-1", "cn-north-4", "eip", "eip-cloud-1", map[string]string{"private_ip": "10.0.0.5", "bandwidth_id": "bw-cloud-1"}),
		weaveTestCloudResource("bw-1", "acc-1", "cn-north-4", "bandwidth", "bw-cloud-1", nil),
	)
	f.relations.rows = append(f.relations.rows, weaveEdgeRow("rel-chain", "ecs-1", "bw-1", domain.RelationDependsOn, domain.TrustT0))

	summary, err := f.service.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if summary.Upgraded != 1 || summary.Downgraded != 0 {
		t.Fatalf("summary = %+v, want upgraded=1", summary)
	}
	edge := findRelation(f.relations.rows, "rel-chain")
	if edge.TrustLevel != domain.TrustT3 {
		t.Fatalf("chain edge trust = %s, want T3", edge.TrustLevel)
	}
}

// 缺少中间 EIP 或带宽不匹配时链式验证器不得背书：T0 保持 T0，不虚高。
func TestWeaveLifecycleChainEvidenceNoFalsePositive(t *testing.T) {
	f := newWeaveLifecycleFixture()
	f.resources.rows = append(f.resources.rows,
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "ecs-cloud-1", map[string]string{"private_ip": "10.0.0.5"}),
		weaveTestCloudResource("eip-1", "acc-1", "cn-north-4", "eip", "eip-cloud-1", map[string]string{"private_ip": "10.0.0.5", "bandwidth_id": "bw-other"}),
		weaveTestCloudResource("bw-1", "acc-1", "cn-north-4", "bandwidth", "bw-cloud-1", nil),
	)
	f.relations.rows = append(f.relations.rows, weaveEdgeRow("rel-chain", "ecs-1", "bw-1", domain.RelationDependsOn, domain.TrustT0))

	summary, err := f.service.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if summary.Upgraded != 0 || summary.Unchanged != 1 {
		t.Fatalf("summary = %+v, want unchanged=1 upgraded=0", summary)
	}
	if edge := findRelation(f.relations.rows, "rel-chain"); edge.TrustLevel != domain.TrustT0 {
		t.Fatalf("mismatched chain edge trust = %s, want T0", edge.TrustLevel)
	}
}
