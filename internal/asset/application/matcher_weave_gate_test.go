package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
)

// 编织边消费门禁矩阵（adr-huawei-native-first-sync W4：执行链路硬隔离非 verified）。
//
// 执行/自动化消费链：告警归属 → runbook 推荐 → 执行目标。归属是唯一消费拓扑边的
// 入口，门槛硬编码 ≥T3（verified），不可配置关闭。编织边三档映射（W1）：
// verified→T3 可驱动权威归属；inferred→T1 只进候选通道（展示"归属待确认"）；
// hypothesis→T0 两个通道都不进。空级别编织边按 T0 兜底不虚高（W1 评审）。

func weaveEdge(id, source, trust string) domain.ResourceRelation {
	return domain.ResourceRelation{
		ID: id, SourceResourceID: source, TargetResourceID: "res-rds",
		RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIWeave, TrustLevel: trust,
	}
}

func TestWeaveVerifiedEdgeDrivesAuthoritativeAttribution(t *testing.T) {
	apps, resources, relations := cloudMatcherFixture()
	// verified 编织边（T3，验证器管道命中确定性证据）与 manual/cloud_sync 同级，
	// 可驱动权威归属——这是"执行只消费 verified"的正面通道。
	relations.rows = []domain.ResourceRelation{weaveEdge("rel-weave-v", "res-payment", domain.TrustT3)}
	svc := NewMatcherService(apps, resources, nil, relations)
	out, err := svc.Match(context.Background(), cloudMatcherInput())
	if err != nil {
		t.Fatalf("match weave verified edge: %v", err)
	}
	if out.ResourceID != "res-rds" || out.ApplicationID != "app-payment" {
		t.Fatalf("verified (T3) weave edge must drive authoritative attribution: %+v", out)
	}
	// 权威归属成立时无候选语义。
	if candidate := svc.ResolveCandidateApplication(context.Background(), "res-rds"); candidate != nil {
		t.Fatalf("authoritative attribution leaves no candidate semantics: %+v", candidate)
	}
}

func TestWeaveInferredEdgeCandidateOnly(t *testing.T) {
	apps, resources, relations := cloudMatcherFixture()
	// inferred 编织边（T1，间接证据）：不得写入权威归属，但可进候选通道——
	// 诊断展示"归属待确认"带出处，正是 verified+inferred 诊断消费的语义。
	relations.rows = []domain.ResourceRelation{weaveEdge("rel-weave-i", "res-payment", domain.TrustT1)}
	svc := NewMatcherService(apps, resources, nil, relations)
	out, err := svc.Match(context.Background(), cloudMatcherInput())
	if err != nil {
		t.Fatalf("match weave inferred edge: %v", err)
	}
	if out.ResourceID != "res-rds" || out.ApplicationID != "" {
		t.Fatalf("inferred (T1) weave edge must not infer authoritative ownership: %+v", out)
	}
	candidate := svc.ResolveCandidateApplication(context.Background(), "res-rds")
	if candidate == nil {
		t.Fatal("inferred (T1) weave edge should yield candidate attribution with provenance")
	}
	if candidate.ApplicationID != "app-payment" || candidate.TrustLevel != domain.TrustT1 {
		t.Fatalf("candidate carries app and T1 provenance: %+v", candidate)
	}
}

func TestWeaveHypothesisEdgeExcludedEverywhere(t *testing.T) {
	apps, resources, relations := cloudMatcherFixture()
	// hypothesis 编织边（T0，纯推断）：权威归属与候选通道都不得消费——
	// 纯推断不构成任何归属线索（执行硬隔离 + 候选通道 T1/T2 过滤双重排除）。
	relations.rows = []domain.ResourceRelation{weaveEdge("rel-weave-h", "res-payment", domain.TrustT0)}
	svc := NewMatcherService(apps, resources, nil, relations)
	out, err := svc.Match(context.Background(), cloudMatcherInput())
	if err != nil {
		t.Fatalf("match weave hypothesis edge: %v", err)
	}
	if out.ResourceID != "res-rds" || out.ApplicationID != "" {
		t.Fatalf("hypothesis (T0) weave edge must not infer authoritative ownership: %+v", out)
	}
	if candidate := svc.ResolveCandidateApplication(context.Background(), "res-rds"); candidate != nil {
		t.Fatalf("hypothesis (T0) weave edge must not yield candidate attribution: %+v", candidate)
	}
}

func TestWeaveEmptyTrustLevelFloorsToT0(t *testing.T) {
	apps, resources, relations := cloudMatcherFixture()
	// 空级别编织边按 origin 默认 T0 兜底（DefaultTrustForRelationOrigin）——
	// 不得依赖默认值虚高参与归属，两个通道都排除。
	relations.rows = []domain.ResourceRelation{weaveEdge("rel-weave-empty", "res-payment", "")}
	svc := NewMatcherService(apps, resources, nil, relations)
	out, err := svc.Match(context.Background(), cloudMatcherInput())
	if err != nil {
		t.Fatalf("match empty-level weave edge: %v", err)
	}
	if out.ApplicationID != "" {
		t.Fatalf("empty-level weave edge must floor to T0 and stay out of attribution: %+v", out)
	}
	if candidate := svc.ResolveCandidateApplication(context.Background(), "res-rds"); candidate != nil {
		t.Fatalf("empty-level weave edge must not yield candidate: %+v", candidate)
	}
}
