package application

import (
	"context"
	"testing"
)

func TestDeriveFreeQuestionMetricQueries(t *testing.T) {
	now := int64(1_700_100_000)
	ecs := &AssetContext{
		ResourceID: "res-1", CloudResourceType: "ecs", CloudResourceID: "ecs-1",
		AccountID: "acc-1", Region: "cn-north-4",
		Labels: map[string]string{
			"namespace": "SYS.ECS", "dim_name": "instance_id", "instance_id": "ecs-1",
		},
	}
	queries := deriveFreeQuestionMetricQueries(ecs, now)
	if len(queries) != 2 || queries[0].Metric != "cpu_util" || queries[1].Metric != "mem_util" {
		t.Fatalf("unexpected ecs free metric queries: %+v", queries)
	}
	for _, q := range queries {
		if q.From != now-24*3600 || q.To != now || q.Period != 300 {
			t.Fatalf("unexpected window/period: %+v", q)
		}
		if q.Namespace != "SYS.ECS" || q.Dimensions["instance_id"] != "ecs-1" {
			t.Fatalf("coordinates missing: %+v", q)
		}
	}
	rds := &AssetContext{
		ResourceID: "res-rds", CloudResourceType: "rds", CloudResourceID: "rds-1",
		AccountID: "acc-1", Region: "cn-north-4",
		Labels: map[string]string{
			"namespace": "SYS.RDS", "dim_name": "rds_instance_id", "rds_instance_id": "rds-1",
		},
	}
	queries = deriveFreeQuestionMetricQueries(rds, now)
	if len(queries) != 2 || queries[0].Metric != "rds001_cpu_util" {
		t.Fatalf("unexpected rds free metric queries: %+v", queries)
	}
	// 无云坐标（无账号/区域）不发起查询。
	noCoord := &AssetContext{ResourceID: "res-2", CloudResourceType: "ecs"}
	if got := deriveFreeQuestionMetricQueries(noCoord, now); len(got) != 0 {
		t.Fatalf("resource without coordinates must not query metrics: %+v", got)
	}
}

func TestBuildCMDBTopologyQueryFallbackAndAnchors(t *testing.T) {
	resource := &AssetContext{
		ResourceID: "res-1", CloudResourceID: "ecs-1", AccountID: "acc-1",
		Region: "cn-north-4", CloudResourceType: "ECS", ApplicationID: "app-1",
	}
	q, status, reason := buildCMDBTopologyQuery(resource, nil)
	if status != "" {
		t.Fatalf("unexpected skip: %s %s", status, reason)
	}
	if q.ResourceID != "res-1" || q.CloudResourceID != "ecs-1" || q.AccountID != "acc-1" ||
		q.CloudResourceType != "ecs" || q.ApplicationID != "app-1" ||
		q.MaxNodes != cmdbToolDefaultMaxNodes || q.MaxEdges != cmdbToolDefaultMaxEdges {
		t.Fatalf("unexpected fallback query: %+v", q)
	}
	// 显式参数优先并封顶。
	q, status, _ = buildCMDBTopologyQuery(nil, map[string]any{
		"resource_id": "res-2", "max_nodes": 999, "max_edges": 999,
	})
	if status != "" || q.ResourceID != "res-2" || q.MaxNodes != cmdbToolMaxNodes || q.MaxEdges != cmdbToolMaxEdges {
		t.Fatalf("unexpected capped query: status=%s %+v", status, q)
	}
	// 无任何锚点跳过。
	if _, status, reason := buildCMDBTopologyQuery(nil, nil); status != "skipped" || reason != "no_resource_anchor" {
		t.Fatalf("expected skipped/no_resource_anchor, got %s/%s", status, reason)
	}
	// cloud 容器应用不作为锚点。
	cloudApp := &AssetContext{CloudResourceID: "ecs-1", AccountID: "acc-1", ApplicationID: "cloud-acc-1"}
	q, status, _ = buildCMDBTopologyQuery(cloudApp, nil)
	if status != "" || q.ApplicationID != "" || q.CloudResourceID != "ecs-1" {
		t.Fatalf("cloud application must be ignored as anchor: %+v", q)
	}
}

type fakeFreeServiceResolver struct {
	resolved *ApplicationLogServiceResolution
	q        ApplicationLogServiceResolveQuery
}

func (f *fakeFreeServiceResolver) ResolveServiceCandidates(_ context.Context, _ string, q ApplicationLogServiceResolveQuery) (*ApplicationLogServiceResolution, error) {
	f.q = q
	return f.resolved, nil
}

func TestResolveFreeServiceCandidatesUsesResourceCoordinates(t *testing.T) {
	resolver := &fakeFreeServiceResolver{resolved: &ApplicationLogServiceResolution{
		ServiceCandidates:    []string{"order-svc", "order-svc", " "},
		CandidateSources:     map[string]string{"order-svc": "cmdb_application"},
		CandidateTrustLevels: map[string]string{"order-svc": "T2"},
		Limitations:          []string{"cmdb_dependency_missing"},
	}}
	svc := &ChatService{serviceResolver: resolver}
	resource := &AssetContext{
		ResourceID: "res-1", CloudResourceID: "ecs-1", AccountID: "acc-1",
		Region: "cn-north-4", CloudResourceType: "ECS", ApplicationID: "app-1",
	}
	names, sources, trust, limitations := svc.resolveFreeServiceCandidates(context.Background(), "u-1", resource)
	if len(names) != 1 || names[0] != "order-svc" {
		t.Fatalf("unexpected candidates: %v", names)
	}
	if sources["order-svc"] != "cmdb_application" || trust["order-svc"] != "T2" {
		t.Fatalf("candidate provenance missing: %v %v", sources, trust)
	}
	if len(limitations) != 1 || limitations[0] != "cmdb_dependency_missing" {
		t.Fatalf("limitations not preserved: %v", limitations)
	}
	if resolver.q.CloudResourceID != "ecs-1" || resolver.q.ApplicationID != "app-1" ||
		resolver.q.CloudResourceType != "ecs" || resolver.q.AccountID != "acc-1" {
		t.Fatalf("resolver query wrong: %+v", resolver.q)
	}
}
