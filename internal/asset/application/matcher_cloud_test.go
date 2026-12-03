package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
)

func cloudMatcherFixture() (*fakeAppRepo, *fakeResRepo, *fakeRelationRepo) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"payment-service": {ID: "app-payment", Name: "payment-service"},
		"usage-service":   {ID: "app-usage", Name: "usage-service"},
		"cloud-container": {ID: "cloud-account-x", Name: "huawei_cloud-cloud-acc"},
	}}
	resources := &fakeResRepo{rows: []domain.Resource{
		{ID: "res-rds", ApplicationID: "cloud-account-x", Name: "shared-postgres", Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-cloud", Region: "cn-south-1", CloudResourceType: "rds", CloudResourceID: "rds-cloud-1"},
		{ID: "res-payment", ApplicationID: "app-payment", Name: "payment-api", Source: domain.ResourceSourceManual},
		{ID: "res-usage", ApplicationID: "app-usage", Name: "usage-worker", Source: domain.ResourceSourceManual},
	}}
	relations := &fakeRelationRepo{rows: []domain.ResourceRelation{
		{ID: "rel-1", SourceResourceID: "res-payment", TargetResourceID: "res-rds", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual},
	}}
	return apps, resources, relations
}

func cloudMatcherInput() MatchInput {
	return MatchInput{
		SourceType:   "huawei_ces",
		ResourceType: "rds",
		Labels: map[string]string{
			"cloud_resource_id": "rds-cloud-1",
			"account_id":        "acc-cloud",
			"region":            "cn-south-1",
			"resource_type":     "rds",
		},
	}
}

func TestMatcherServiceCloudResourceInfersSingleDependencyApplication(t *testing.T) {
	apps, resources, relations := cloudMatcherFixture()
	svc := NewMatcherService(apps, resources, nil, relations)
	out, err := svc.Match(context.Background(), cloudMatcherInput())
	if err != nil {
		t.Fatalf("match cloud resource: %v", err)
	}
	if out.ResourceID != "res-rds" || out.ResourceName != "shared-postgres" {
		t.Fatalf("cloud resource was not resolved: %+v", out)
	}
	if out.ApplicationID != "app-payment" || out.ApplicationName != "payment-service" {
		t.Fatalf("dependency application was not inferred: %+v", out)
	}
}

func TestMatcherServiceCloudResourceDoesNotGuessAcrossMultipleApplications(t *testing.T) {
	apps, resources, relations := cloudMatcherFixture()
	relations.rows = append(relations.rows, domain.ResourceRelation{
		ID: "rel-2", SourceResourceID: "res-usage", TargetResourceID: "res-rds", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual,
	})
	svc := NewMatcherService(apps, resources, nil, relations)
	out, err := svc.Match(context.Background(), cloudMatcherInput())
	if err != nil {
		t.Fatalf("match cloud resource: %v", err)
	}
	if out.ResourceID != "res-rds" {
		t.Fatalf("unique resource must still be linked when application is ambiguous: %+v", out)
	}
	if out.ApplicationID != "" || out.ApplicationName != "" {
		t.Fatalf("multiple business applications must not be guessed: %+v", out)
	}
}

func TestMatcherServiceCloudResourceAmbiguousOrReverseEdgeNotUsed(t *testing.T) {
	apps, resources, relations := cloudMatcherFixture()
	// 反向边表示 RDS 依赖 payment，而不是 payment 依赖 RDS，不能用于归属推断。
	relations.rows = []domain.ResourceRelation{{ID: "rel-reverse", SourceResourceID: "res-rds", TargetResourceID: "res-payment", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual}}
	svc := NewMatcherService(apps, resources, nil, relations)
	out, err := svc.Match(context.Background(), cloudMatcherInput())
	if err != nil {
		t.Fatalf("match cloud resource: %v", err)
	}
	if out.ResourceID != "res-rds" || out.ApplicationID != "" {
		t.Fatalf("reverse edge must not infer application: %+v", out)
	}

	// adr-cmdb-trust-provenance 决策 3：归属按可信度级别过滤而非 origin 一刀切。
	// cloud_sync 的 depends_on 属 T3 平台观测（实践中云同步只写 attached_to，不写 depends_on），
	// 方向正确时可以参与归属；attached_to 等类型从来不是 depends_on，天然不参与。
	relations.rows = []domain.ResourceRelation{{ID: "rel-cloud", SourceResourceID: "res-payment", TargetResourceID: "res-rds", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginCloudSync}}
	out, err = svc.Match(context.Background(), cloudMatcherInput())
	if err != nil {
		t.Fatalf("match cloud-derived edge: %v", err)
	}
	if out.ResourceID != "res-rds" || out.ApplicationID != "app-payment" {
		t.Fatalf("T3 cloud-observed depends_on edge may infer ownership per ADR: %+v", out)
	}

	// AI 自动产物（T1/T2 名称类证据）不得写入权威归属——自证闭环的核心防线。
	relations.rows = []domain.ResourceRelation{{ID: "rel-ai", SourceResourceID: "res-payment", TargetResourceID: "res-rds", RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIAuto, TrustLevel: domain.TrustT2}}
	out, err = svc.Match(context.Background(), cloudMatcherInput())
	if err != nil {
		t.Fatalf("match ai-auto edge: %v", err)
	}
	if out.ResourceID != "res-rds" || out.ApplicationID != "" {
		t.Fatalf("ai_auto T2 edge must not infer authoritative ownership: %+v", out)
	}

	resources.rows = append(resources.rows, domain.Resource{ID: "res-rds-copy", ApplicationID: "cloud-account-x", Name: "copy", Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-cloud", Region: "cn-south-1", CloudResourceType: "rds", CloudResourceID: "rds-cloud-1"})
	out, err = svc.Match(context.Background(), cloudMatcherInput())
	if err != nil {
		t.Fatalf("match ambiguous cloud resource: %v", err)
	}
	if out.ResourceID != "" || out.ApplicationID != "" {
		t.Fatalf("ambiguous cloud resource must not choose first candidate: %+v", out)
	}
}

func TestMatcherServiceDefaultApplicationWinsAndCloudResourceCompletesResource(t *testing.T) {
	apps, resources, relations := cloudMatcherFixture()
	svc := NewMatcherService(apps, resources, nil, relations)
	in := cloudMatcherInput()
	in.ApplicationName = "usage-service"
	out, err := svc.Match(context.Background(), in)
	if err != nil {
		t.Fatalf("match explicit application: %v", err)
	}
	if out.ApplicationID != "app-usage" {
		t.Fatalf("explicit application match must win over dependency inference: %+v", out)
	}
	if out.ResourceID != "res-rds" || out.ResourceName != "shared-postgres" {
		t.Fatalf("cloud resource must still complete exact resource link: %+v", out)
	}
}

func TestMatcherServiceCloudResourceUsesExplicitBusinessApplicationOwnership(t *testing.T) {
	apps, resources, relations := cloudMatcherFixture()
	for i := range resources.rows {
		if resources.rows[i].ID == "res-rds" {
			resources.rows[i].ApplicationID = "app-usage"
		}
	}
	svc := NewMatcherService(apps, resources, nil, relations)
	out, err := svc.Match(context.Background(), cloudMatcherInput())
	if err != nil {
		t.Fatalf("match explicit cloud resource owner: %v", err)
	}
	if out.ApplicationID != "app-usage" || out.ApplicationName != "usage-service" {
		t.Fatalf("explicit cloud resource application ownership must win over dependency inference: %+v", out)
	}
}

func TestMatcherServiceCloudResourceTypeNarrowsOnlyOnConflict(t *testing.T) {
	apps, resources, relations := cloudMatcherFixture()
	resources.rows = []domain.Resource{
		{ID: "res-eip", ApplicationID: "cloud-container", Name: "public-ip", Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-cloud", Region: "cn-south-1", CloudResourceType: "eip", CloudResourceID: "vpc-cloud-1"},
		{ID: "res-vpc", ApplicationID: "cloud-container", Name: "vpc-main", Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-cloud", Region: "cn-south-1", CloudResourceType: "vpc", CloudResourceID: "vpc-cloud-1"},
	}
	svc := NewMatcherService(apps, resources, nil, relations)
	in := cloudMatcherInput()
	in.ResourceType = "vpc"
	in.Labels["cloud_resource_id"] = "vpc-cloud-1"
	in.Labels["resource_type"] = "vpc"
	out, err := svc.Match(context.Background(), in)
	if err != nil {
		t.Fatalf("match conflicting vpc resource: %v", err)
	}
	if out.ResourceID != "res-vpc" {
		t.Fatalf("resource_type must narrow ambiguous cloud id candidates: %+v", out)
	}

	// 粗粒度 SYS.VPC 告警打到的可能是按维度细分后的 eip；没有 ID 冲突时不因类型不一致而漏配。
	resources.rows = resources.rows[:1]
	out, err = svc.Match(context.Background(), in)
	if err != nil {
		t.Fatalf("match dimension-scoped vpc resource: %v", err)
	}
	if out.ResourceID != "res-eip" {
		t.Fatalf("coarse namespace type must not reject exact unique cloud resource: %+v", out)
	}
}

type staticMatchRuleRepo struct {
	rows []domain.MatchRule
}

func (r *staticMatchRuleRepo) Create(context.Context, *domain.MatchRule) error { return nil }
func (r *staticMatchRuleRepo) Update(context.Context, *domain.MatchRule) error { return nil }
func (r *staticMatchRuleRepo) Delete(context.Context, string) error            { return nil }
func (r *staticMatchRuleRepo) GetByID(context.Context, string) (*domain.MatchRule, error) {
	return nil, domain.ErrNotFound
}
func (r *staticMatchRuleRepo) List(context.Context) ([]domain.MatchRule, error) { return r.rows, nil }
func (r *staticMatchRuleRepo) ListEnabledByPriority(context.Context) ([]domain.MatchRule, error) {
	return r.rows, nil
}
func (r *staticMatchRuleRepo) ListPaged(context.Context, domain.MatchRuleFilter) ([]domain.MatchRule, int64, error) {
	return r.rows, int64(len(r.rows)), nil
}
func (r *staticMatchRuleRepo) CountByApplicationID(context.Context, string) (int64, error) {
	return 0, nil
}
func (r *staticMatchRuleRepo) CountByResourceID(context.Context, string) (int64, error) {
	return 0, nil
}

func TestMatcherServiceRuleWinsAndCloudResourceCompletesMissingResource(t *testing.T) {
	apps, resources, relations := cloudMatcherFixture()
	rules := &staticMatchRuleRepo{rows: []domain.MatchRule{{
		ID: "rule-1", Enabled: true, Priority: 1, SourceType: domain.MatchSourceAll,
		LabelKey: "rule_name", LabelValuePattern: "pg*", TargetType: domain.TargetApplication, ApplicationID: "app-usage",
	}}}
	svc := NewMatcherService(apps, resources, rules, relations)
	in := cloudMatcherInput()
	in.Labels["rule_name"] = "pg告警规则"
	out, err := svc.Match(context.Background(), in)
	if err != nil {
		t.Fatalf("match rule plus cloud resource: %v", err)
	}
	if out.ApplicationID != "app-usage" || out.ApplicationName != "usage-service" {
		t.Fatalf("configured application rule must win: %+v", out)
	}
	if out.ResourceID != "res-rds" || out.ResourceName != "shared-postgres" {
		t.Fatalf("cloud resource must still complete missing resource after rule match: %+v", out)
	}
}
