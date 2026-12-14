package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

func appMetricsTestSetup(resources []domain.Resource) (*fakeAppRepo, *fakeResRepo) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"app-1": {ID: "app-1", Name: "订单服务"},
	}}
	return apps, &fakeResRepo{rows: resources}
}

func newAppMetricsSvc(apps *fakeAppRepo, repo *fakeResRepo, port ResourceMetricsQueryPort) *AssetService {
	svc := NewAssetService(apps, repo, nil, nil, nil, NoopAuditRecorder{}, nil)
	svc.SetMetricsQueryPort(port)
	return svc
}

func cloudResource(id, appID, cloudType string) domain.Resource {
	return domain.Resource{
		ID: id, ApplicationID: appID, Name: "资源-" + id,
		ResourceType: "host", IntegrationAccountID: "acc-1",
		CloudResourceID: "cloud-" + id, CloudResourceType: cloudType, Region: "cn-north-4",
	}
}

func TestApplicationMetricsHappyPath(t *testing.T) {
	apps, repo := appMetricsTestSetup([]domain.Resource{
		cloudResource("res-a", "app-1", "ecs"),
		cloudResource("res-b", "app-1", "rds"),
		cloudResource("res-other", "app-2", "ecs"),
	})
	port := &fakeMetricsQueryPort{}
	svc := newAppMetricsSvc(apps, repo, port)
	out, err := svc.QueryApplicationMetrics(context.Background(), "u1", "app-1", "6h")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Degraded {
		t.Fatalf("must not degrade, reason=%s", out.Reason)
	}
	if len(out.Resources) != 2 {
		t.Fatalf("app-1 has 2 resources, got %d rows", len(out.Resources))
	}
	for _, row := range out.Resources {
		if row.Degraded {
			t.Fatalf("row %s must not degrade: %s", row.ResourceID, row.Reason)
		}
	}
	// ecs 3 metrics + rds 2 metrics = 5 queries; app-2 resource must not enter
	if port.calls != 5 {
		t.Fatalf("want 5 port calls (3 ecs + 2 rds) got %d", port.calls)
	}
	if out.Window != "6h" {
		t.Fatalf("window wrong: %s", out.Window)
	}
}

func TestApplicationMetricsNoResources(t *testing.T) {
	apps, repo := appMetricsTestSetup(nil)
	svc := newAppMetricsSvc(apps, repo, &fakeMetricsQueryPort{})
	out, err := svc.QueryApplicationMetrics(context.Background(), "u1", "app-1", "1h")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !out.Degraded || out.Reason != "no_resources" {
		t.Fatalf("want no_resources degradation, got %+v", out)
	}
}

func TestApplicationMetricsRowLevelDegradation(t *testing.T) {
	nonCloud := domain.Resource{ID: "res-manual", ApplicationID: "app-1", Name: "手工主机", ResourceType: "host"}
	unmapped := cloudResource("res-elb", "app-1", "elb")
	apps, repo := appMetricsTestSetup([]domain.Resource{
		nonCloud, unmapped, cloudResource("res-ecs", "app-1", "ecs"),
	})
	svc := newAppMetricsSvc(apps, repo, &fakeMetricsQueryPort{})
	out, err := svc.QueryApplicationMetrics(context.Background(), "u1", "app-1", "1h")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.Resources) != 3 {
		t.Fatalf("all resources must appear as rows (no silent drop), got %d", len(out.Resources))
	}
	rows := map[string]string{}
	for _, row := range out.Resources {
		rows[row.ResourceID] = row.Reason
	}
	if rows["res-manual"] != "no_integration_binding" {
		t.Fatalf("manual resource must degrade no_integration_binding, got %q", rows["res-manual"])
	}
	if rows["res-elb"] != "unmapped_resource_type" {
		t.Fatalf("elb must degrade unmapped_resource_type, got %q", rows["res-elb"])
	}
	if rows["res-ecs"] != "" {
		t.Fatalf("ecs row must be healthy, got %q", rows["res-ecs"])
	}
}

func TestApplicationMetricsQueryableOrdering(t *testing.T) {
	apps, repo := appMetricsTestSetup([]domain.Resource{
		cloudResource("res-zz-ecs", "app-1", "ecs"),
		{ID: "res-aa-manual", ApplicationID: "app-1", Name: "手工", ResourceType: "host"},
	})
	svc := newAppMetricsSvc(apps, repo, &fakeMetricsQueryPort{})
	out, err := svc.QueryApplicationMetrics(context.Background(), "u1", "app-1", "1h")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Resources[0].ResourceID != "res-zz-ecs" {
		t.Fatalf("queryable resource must sort first, got %s", out.Resources[0].ResourceID)
	}
}

func TestApplicationMetricsTruncation(t *testing.T) {
	resources := make([]domain.Resource, 0, 12)
	for i := 0; i < 12; i++ {
		id := "res-" + string(rune('a'+i))
		resources = append(resources, cloudResource(id, "app-1", "ecs"))
	}
	apps, repo := appMetricsTestSetup(resources)
	port := &fakeMetricsQueryPort{}
	svc := newAppMetricsSvc(apps, repo, port)
	out, err := svc.QueryApplicationMetrics(context.Background(), "u1", "app-1", "1h")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !out.TruncatedResources {
		t.Fatal("12 resources must truncate to 10 with flag")
	}
	if len(out.Resources) != maxApplicationMetricResources {
		t.Fatalf("want %d rows got %d", maxApplicationMetricResources, len(out.Resources))
	}
	if port.calls != maxApplicationMetricResources*3 {
		t.Fatalf("want %d port calls got %d", maxApplicationMetricResources*3, port.calls)
	}
}

func TestApplicationMetricsPerMetricFailureNotBlockingRow(t *testing.T) {
	apps, repo := appMetricsTestSetup([]domain.Resource{cloudResource("res-a", "app-1", "ecs")})
	port := &fakeMetricsQueryPort{failOn: "cpu_util"}
	svc := newAppMetricsSvc(apps, repo, port)
	out, err := svc.QueryApplicationMetrics(context.Background(), "u1", "app-1", "1h")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	row := out.Resources[0]
	if row.Degraded {
		t.Fatal("single metric failure must not degrade whole row")
	}
	failed, healthy := 0, 0
	for _, m := range row.Metrics {
		if m.Degraded {
			failed++
		} else {
			healthy++
		}
	}
	if failed != 1 || healthy != 2 {
		t.Fatalf("want 1 failed + 2 healthy metrics, got %d/%d", failed, healthy)
	}
}

func TestApplicationMetricsAppMissingIsError(t *testing.T) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{}}
	svc := newAppMetricsSvc(apps, &fakeResRepo{}, &fakeMetricsQueryPort{})
	_, err := svc.QueryApplicationMetrics(context.Background(), "u1", "app-missing", "1h")
	if err == nil {
		t.Fatal("missing application must be error not degradation")
	}
	if apperr.FromError(err).Code != apperr.CodeNotFound {
		t.Fatalf("want not_found, got %v", apperr.FromError(err).Code)
	}
}

func TestApplicationMetricsInvalidWindow(t *testing.T) {
	apps, repo := appMetricsTestSetup([]domain.Resource{cloudResource("res-a", "app-1", "ecs")})
	svc := newAppMetricsSvc(apps, repo, &fakeMetricsQueryPort{})
	_, err := svc.QueryApplicationMetrics(context.Background(), "u1", "app-1", "7d")
	if err == nil || apperr.FromError(err).Code != apperr.CodeInvalidArgument {
		t.Fatalf("invalid window must be invalid_argument, got %v", err)
	}
}

func TestApplicationMetricsNilPortUnavailable(t *testing.T) {
	apps, repo := appMetricsTestSetup(nil)
	svc := NewAssetService(apps, repo, nil, nil, nil, NoopAuditRecorder{}, nil)
	if _, err := svc.QueryApplicationMetrics(context.Background(), "u1", "app-1", "1h"); err == nil {
		t.Fatal("nil port must be unavailable error")
	}
}
