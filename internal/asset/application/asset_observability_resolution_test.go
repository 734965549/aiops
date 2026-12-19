package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
)

func newObservabilityResolutionFixture() (*AssetService, *fakeAppRepo, *fakeResRepo, *fakeRelationRepo) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"payment-service": {ID: "app-payment", Name: "payment-service", ObservabilityServiceNames: []string{"svc-payment", "svc-payment-canary"}},
		"usage-service":   {ID: "app-usage", Name: "usage-service", ObservabilityServiceNames: []string{"svc-usage"}},
	}}
	resources := &fakeResRepo{rows: []domain.Resource{
		{ID: "res-rds", ApplicationID: "cloud-account-x", Name: "shared-rds", Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-cloud", Region: "cn-south-1", CloudResourceType: "rds", CloudResourceID: "rds-cloud-1"},
		{ID: "res-payment", ApplicationID: "app-payment", Name: "payment-api", ResourceType: "service", Source: domain.ResourceSourceManual},
		{ID: "res-usage", ApplicationID: "app-usage", Name: "usage-worker", ResourceType: "service", Source: domain.ResourceSourceManual},
		{ID: "res-outgoing", ApplicationID: "app-usage", Name: "outgoing", ResourceType: "service", Source: domain.ResourceSourceManual},
	}}
	relations := &fakeRelationRepo{rows: []domain.ResourceRelation{
		{ID: "rel-1", SourceResourceID: "res-payment", TargetResourceID: "res-rds", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual},
		{ID: "rel-2", SourceResourceID: "res-usage", TargetResourceID: "res-rds", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual},
		// 反向边表示 RDS 依赖别人，不能当作该 RDS 的上游业务应用。
		{ID: "rel-3", SourceResourceID: "res-rds", TargetResourceID: "res-outgoing", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual},
	}}
	svc := NewAssetService(apps, resources, nil, nil, nil, nil, relations)
	svc.SetDataScope(&fakeResourceAuthz{allowed: true}, &fakeAccountScope{ownerTeam: "sre"})
	return svc, apps, resources, relations
}

func TestResolveObservabilityServiceCandidatesHybridOrder(t *testing.T) {
	svc, _, _, _ := newObservabilityResolutionFixture()
	resolved, err := svc.ResolveObservabilityServiceCandidates(context.Background(), "u-1", ObservabilityServiceResolutionQuery{
		CloudResourceID: "rds-cloud-1", AccountID: "acc-cloud", Region: "cn-south-1", CloudResourceType: "rds",
	})
	if err != nil {
		t.Fatalf("resolve candidates: %v", err)
	}
	if resolved.Status != observabilityResolutionResolved || resolved.ResourceID != "res-rds" {
		t.Fatalf("unexpected resolution: %+v", resolved)
	}
	got := make([]string, 0, len(resolved.Candidates))
	for _, candidate := range resolved.Candidates {
		got = append(got, candidate.Name)
	}
	want := []string{"svc-payment", "svc-payment-canary", "payment-service", "payment-api", "svc-usage", "usage-service", "usage-worker"}
	if len(got) != len(want) {
		t.Fatalf("unexpected candidates: got=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("candidate order mismatch at %d: got=%v want=%v", i, got, want)
		}
	}
	if resolved.Candidates[0].Source != "cmdb_alias" || resolved.Candidates[2].Source != "cmdb_application" || resolved.Candidates[3].Source != "cmdb_resource" {
		t.Fatalf("candidate provenance missing: %+v", resolved.Candidates[:4])
	}
	for _, candidate := range resolved.Candidates {
		if candidate.Name == "outgoing" {
			t.Fatalf("reverse depends_on edge must not contribute candidates: %+v", resolved.Candidates)
		}
	}
}

func TestResolveObservabilityServiceCandidatesUnregisteredAmbiguousAndNoDependency(t *testing.T) {
	svc, _, _, relations := newObservabilityResolutionFixture()
	missing, err := svc.ResolveObservabilityServiceCandidates(context.Background(), "u-1", ObservabilityServiceResolutionQuery{CloudResourceID: "missing", AccountID: "acc-cloud"})
	if err != nil || missing.Status != observabilityResolutionUnregistered || missing.Limitations[0] != "cmdb_resource_unregistered" {
		t.Fatalf("unexpected unregistered result: %+v err=%v", missing, err)
	}

	// 同账号/region/type 出现两条记录时必须 ambiguous，不能默认选择第一条。
	resources := &fakeResRepo{rows: []domain.Resource{
		{ID: "res-rds-a", ApplicationID: "cloud-account-x", Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-cloud", Region: "cn-south-1", CloudResourceType: "rds", CloudResourceID: "rds-cloud-1"},
		{ID: "res-rds-b", ApplicationID: "cloud-account-x", Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-cloud", Region: "cn-south-1", CloudResourceType: "rds", CloudResourceID: "rds-cloud-1"},
	}}
	ambiguousSvc := NewAssetService(&fakeAppRepo{apps: map[string]domain.Application{}}, resources, nil, nil, nil, nil, &fakeRelationRepo{})
	ambiguousSvc.SetDataScope(&fakeResourceAuthz{allowed: true}, &fakeAccountScope{})
	ambiguous, err := ambiguousSvc.ResolveObservabilityServiceCandidates(context.Background(), "u-1", ObservabilityServiceResolutionQuery{CloudResourceID: "rds-cloud-1", AccountID: "acc-cloud", Region: "cn-south-1", CloudResourceType: "rds"})
	if err != nil || ambiguous.Status != observabilityResolutionAmbiguous || ambiguous.Limitations[0] != "cmdb_resource_ambiguous" {
		t.Fatalf("unexpected ambiguous result: %+v err=%v", ambiguous, err)
	}

	relations.rows = nil
	noDependency, err := svc.ResolveObservabilityServiceCandidates(context.Background(), "u-1", ObservabilityServiceResolutionQuery{CloudResourceID: "rds-cloud-1", AccountID: "acc-cloud", Region: "cn-south-1", CloudResourceType: "rds"})
	if err != nil || noDependency.Status != observabilityResolutionNoDependency || noDependency.Limitations[0] != "cmdb_dependency_missing" {
		t.Fatalf("unexpected no-dependency result: %+v err=%v", noDependency, err)
	}
}

// TestResolveObservabilityServiceCandidatesTrustGate 覆盖 adr-huawei-native-first-sync W4
// 诊断消费门禁：诊断只读 verified+inferred（T1+）边，hypothesis（T0）边不得产生
// service 候选——纯推断边若生成候选会真实消耗后端查询预算且把臆测喂进证据链。
// T1 编织边可以产生候选，但级别随候选传播（证据/Prompt 标注链已存在）。
func TestResolveObservabilityServiceCandidatesTrustGate(t *testing.T) {
	svc, _, resources, relations := newObservabilityResolutionFixture()
	// 替换为编织边场景：hypothesis（T0）指向 res-payment，inferred（T1）指向 res-usage。
	relations.rows = []domain.ResourceRelation{
		{ID: "rel-hyp", SourceResourceID: "res-payment", TargetResourceID: "res-rds", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIWeave, TrustLevel: domain.TrustT0},
		{ID: "rel-inf", SourceResourceID: "res-usage", TargetResourceID: "res-rds", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIWeave, TrustLevel: domain.TrustT1},
	}
	_ = resources

	resolved, err := svc.ResolveObservabilityServiceCandidates(context.Background(), "u-1", ObservabilityServiceResolutionQuery{
		CloudResourceID: "rds-cloud-1", AccountID: "acc-cloud", Region: "cn-south-1", CloudResourceType: "rds",
	})
	if err != nil {
		t.Fatalf("resolve candidates: %v", err)
	}
	for _, candidate := range resolved.Candidates {
		if candidate.ResourceID == "res-payment" {
			t.Fatalf("hypothesis (T0) edge must not produce candidates: %+v", resolved.Candidates)
		}
	}
	foundInferred := false
	for _, candidate := range resolved.Candidates {
		if candidate.ResourceID == "res-usage" {
			foundInferred = true
			if candidate.EdgeTrustLevel != domain.TrustT1 {
				t.Fatalf("inferred candidate must carry T1 provenance, got %q", candidate.EdgeTrustLevel)
			}
		}
	}
	if !foundInferred {
		t.Fatal("inferred (T1) weave edge should produce candidates with provenance")
	}
	foundLimitation := false
	for _, limitation := range resolved.Limitations {
		if limitation == "cmdb_dependency_hypothesis_excluded" {
			foundLimitation = true
		}
	}
	if !foundLimitation {
		t.Fatalf("hypothesis exclusion must be honestly registered in limitations: %+v", resolved.Limitations)
	}
}

// TestResolveObservabilityServiceCandidatesHypothesisOnly 锚点只有 T0 边时，
// 状态如实落在 no_dependency 族——不把纯推断当作依赖存在。
func TestResolveObservabilityServiceCandidatesHypothesisOnly(t *testing.T) {
	svc, _, _, relations := newObservabilityResolutionFixture()
	relations.rows = []domain.ResourceRelation{
		{ID: "rel-hyp", SourceResourceID: "res-payment", TargetResourceID: "res-rds", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIWeave, TrustLevel: domain.TrustT0},
		// 空级别编织边按 T0 兜底（DefaultTrustForRelationOrigin），同样不得产生候选。
		{ID: "rel-hyp-empty", SourceResourceID: "res-usage", TargetResourceID: "res-rds", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIWeave},
	}

	resolved, err := svc.ResolveObservabilityServiceCandidates(context.Background(), "u-1", ObservabilityServiceResolutionQuery{
		CloudResourceID: "rds-cloud-1", AccountID: "acc-cloud", Region: "cn-south-1", CloudResourceType: "rds",
	})
	if err != nil {
		t.Fatalf("resolve candidates: %v", err)
	}
	if len(resolved.Candidates) != 0 {
		t.Fatalf("hypothesis-only edges must produce zero candidates: %+v", resolved.Candidates)
	}
	if resolved.Status != observabilityResolutionNoDependency {
		t.Fatalf("hypothesis-only should report no_dependency, got %q", resolved.Status)
	}
}
