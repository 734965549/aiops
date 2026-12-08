package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
)

type fakeMetricsQueryPort struct {
	series    *ResourceMetricSeries
	err       error
	calls     int
	lastInput ResourceMetricQueryInput
	failOn    string // 非空时该 metric 查询失败
}

func (f *fakeMetricsQueryPort) QueryResourceMetric(_ context.Context, _ string, q ResourceMetricQueryInput) (*ResourceMetricSeries, error) {
	f.calls++
	f.lastInput = q
	if f.err != nil {
		return nil, f.err
	}
	if f.failOn != "" && q.Metric == f.failOn {
		return nil, errors.New("provider timeout")
	}
	if f.series != nil {
		return f.series, nil
	}
	return &ResourceMetricSeries{Metric: q.Metric, Unit: "Percent", Points: []MetricPointDTO{{Timestamp: 1, Value: 42}}}, nil
}

func metricsTestResource() domain.Resource {
	return domain.Resource{
		ID:                   "res-1",
		ApplicationID:        "app-1",
		IntegrationAccountID: "acc-1",
		CloudResourceID:      "i-abc123",
		CloudResourceType:    "ecs",
		Region:               "cn-north-4",
	}
}

func newMetricsSvc(repo *fakeResRepo, port ResourceMetricsQueryPort) *AssetService {
	svc := NewAssetService(&fakeAppRepo{}, repo, nil, nil, nil, NoopAuditRecorder{}, nil)
	svc.SetMetricsQueryPort(port)
	return svc
}

func TestResourceMetricsHappyPath(t *testing.T) {
	repo := &fakeResRepo{rows: []domain.Resource{metricsTestResource()}}
	port := &fakeMetricsQueryPort{}
	svc := newMetricsSvc(repo, port)
	out, err := svc.QueryResourceMetrics(context.Background(), "u1", "res-1", "1h")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Degraded {
		t.Fatalf("must not degrade, reason=%s", out.Reason)
	}
	if len(out.Metrics) != 3 {
		t.Fatalf("ecs catalog must yield 3 metrics, got %d", len(out.Metrics))
	}
	if port.calls != 3 {
		t.Fatalf("want 3 port calls got %d", port.calls)
	}
	if port.lastInput.Dimensions["instance_id"] != "i-abc123" {
		t.Fatalf("dimension must carry cloud resource id, got %+v", port.lastInput.Dimensions)
	}
	if port.lastInput.AccountID != "acc-1" || port.lastInput.Namespace != "SYS.ECS" {
		t.Fatalf("account/namespace wrong: %+v", port.lastInput)
	}
}

func TestResourceMetricsNoIntegrationBinding(t *testing.T) {
	res := metricsTestResource()
	res.IntegrationAccountID = ""
	repo := &fakeResRepo{rows: []domain.Resource{res}}
	port := &fakeMetricsQueryPort{}
	svc := newMetricsSvc(repo, port)
	out, err := svc.QueryResourceMetrics(context.Background(), "u1", "res-1", "1h")
	if err != nil {
		t.Fatalf("degradation must not error: %v", err)
	}
	if !out.Degraded || out.Reason != "no_integration_binding" {
		t.Fatalf("want no_integration_binding, got %+v", out)
	}
	if port.calls != 0 {
		t.Fatalf("port must not be called")
	}
}

func TestResourceMetricsUnmappedType(t *testing.T) {
	res := metricsTestResource()
	res.CloudResourceType = "kafka"
	repo := &fakeResRepo{rows: []domain.Resource{res}}
	port := &fakeMetricsQueryPort{}
	svc := newMetricsSvc(repo, port)
	out, _ := svc.QueryResourceMetrics(context.Background(), "u1", "res-1", "1h")
	if !out.Degraded || out.Reason != "unmapped_resource_type" {
		t.Fatalf("want unmapped_resource_type, got %+v", out)
	}
	if len(out.Metrics) != 0 {
		t.Fatalf("unmapped type must yield empty metrics")
	}
}

func TestResourceMetricsPartialDegradation(t *testing.T) {
	repo := &fakeResRepo{rows: []domain.Resource{metricsTestResource()}}
	port := &fakeMetricsQueryPort{failOn: "mem_util"}
	svc := newMetricsSvc(repo, port)
	out, err := svc.QueryResourceMetrics(context.Background(), "u1", "res-1", "1h")
	if err != nil {
		t.Fatalf("partial failure must not error: %v", err)
	}
	if out.Degraded {
		t.Fatalf("partial failure must not degrade whole result")
	}
	var degraded, healthy int
	for _, m := range out.Metrics {
		if m.Degraded {
			degraded++
			if m.Reason != "query_failed" {
				t.Fatalf("want query_failed reason, got %s", m.Reason)
			}
		} else {
			healthy++
		}
	}
	if degraded != 1 || healthy != 2 {
		t.Fatalf("want 1 degraded + 2 healthy, got %d/%d", degraded, healthy)
	}
}

func TestResourceMetricsInvalidWindow(t *testing.T) {
	repo := &fakeResRepo{rows: []domain.Resource{metricsTestResource()}}
	svc := newMetricsSvc(repo, &fakeMetricsQueryPort{})
	_, err := svc.QueryResourceMetrics(context.Background(), "u1", "res-1", "7d")
	if err == nil || !strings.Contains(err.Error(), "invalid window") {
		t.Fatalf("invalid window must error, got %v", err)
	}
}

func TestResourceMetricsRdsCatalog(t *testing.T) {
	res := metricsTestResource()
	res.CloudResourceType = "rds"
	repo := &fakeResRepo{rows: []domain.Resource{res}}
	port := &fakeMetricsQueryPort{}
	svc := newMetricsSvc(repo, port)
	out, _ := svc.QueryResourceMetrics(context.Background(), "u1", "res-1", "24h")
	if len(out.Metrics) != 2 {
		t.Fatalf("rds catalog must yield 2 metrics, got %d", len(out.Metrics))
	}
	if port.lastInput.Dimensions["rds_instance_id"] != "i-abc123" {
		t.Fatalf("rds dimension key wrong: %+v", port.lastInput.Dimensions)
	}
}

func TestResourceMetricsNoPort(t *testing.T) {
	repo := &fakeResRepo{rows: []domain.Resource{metricsTestResource()}}
	svc := NewAssetService(&fakeAppRepo{}, repo, nil, nil, nil, NoopAuditRecorder{}, nil)
	_, err := svc.QueryResourceMetrics(context.Background(), "u1", "res-1", "1h")
	if err == nil {
		t.Fatalf("nil port must fail closed")
	}
}
