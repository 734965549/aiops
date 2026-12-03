package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
)

func TestResolveCandidateApplicationUniqueT2Edge(t *testing.T) {
	apps, resources, relations := cloudMatcherFixture()
	// 把手工边换成 T2 AI 自动边：权威归属不可用，候选归属应唯一命中 payment。
	relations.rows = []domain.ResourceRelation{
		{ID: "rel-ai", SourceResourceID: "res-payment", TargetResourceID: "res-rds", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIAuto, TrustLevel: domain.TrustT2},
	}
	svc := NewMatcherService(apps, resources, nil, relations)
	out := svc.ResolveCandidateApplication(context.Background(), "res-rds")
	if out == nil {
		t.Fatalf("unique T2 edge must yield candidate")
	}
	if out.ApplicationID != "app-payment" || out.TrustLevel != domain.TrustT2 {
		t.Fatalf("candidate carries app and trust level: %+v", out)
	}
}

func TestResolveCandidateApplicationNoneWhenAuthoritativeExists(t *testing.T) {
	apps, resources, relations := cloudMatcherFixture()
	// rel-1 是 manual（T4）边：权威归属已成立，不存在候选语义。
	svc := NewMatcherService(apps, resources, nil, relations)
	if out := svc.ResolveCandidateApplication(context.Background(), "res-rds"); out != nil {
		t.Fatalf("authoritative attribution leaves no candidate semantics: %+v", out)
	}
}

func TestResolveCandidateApplicationAmbiguousDropped(t *testing.T) {
	apps, resources, relations := cloudMatcherFixture()
	relations.rows = []domain.ResourceRelation{
		{ID: "rel-ai-1", SourceResourceID: "res-payment", TargetResourceID: "res-rds", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIAuto, TrustLevel: domain.TrustT2},
		{ID: "rel-ai-2", SourceResourceID: "res-usage", TargetResourceID: "res-rds", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIAuto, TrustLevel: domain.TrustT1},
	}
	svc := NewMatcherService(apps, resources, nil, relations)
	if out := svc.ResolveCandidateApplication(context.Background(), "res-rds"); out != nil {
		t.Fatalf("multiple candidate applications must not be guessed: %+v", out)
	}
}

func TestResolveCandidateApplicationReverseEdgeIgnored(t *testing.T) {
	apps, resources, relations := cloudMatcherFixture()
	// 反向边（RDS 依赖 payment）不参与归属推导。
	relations.rows = []domain.ResourceRelation{
		{ID: "rel-rev", SourceResourceID: "res-rds", TargetResourceID: "res-payment", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIAuto, TrustLevel: domain.TrustT2},
	}
	svc := NewMatcherService(apps, resources, nil, relations)
	if out := svc.ResolveCandidateApplication(context.Background(), "res-rds"); out != nil {
		t.Fatalf("reverse edge must not yield candidate: %+v", out)
	}
}
