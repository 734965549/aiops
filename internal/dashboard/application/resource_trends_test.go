package application

import (
	"context"
	"errors"
	"testing"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
)

type fakeAssetMetricsPort struct {
	result   *AssetMetricsResult
	err      error
	degraded map[string]string // resourceID -> reason
	calls    int
}

func (f *fakeAssetMetricsPort) QueryResourceMetrics(_ context.Context, _, resourceID, _ string) (*AssetMetricsResult, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	if reason, ok := f.degraded[resourceID]; ok {
		return &AssetMetricsResult{Degraded: true, Reason: reason}, nil
	}
	if f.result != nil {
		return f.result, nil
	}
	return &AssetMetricsResult{
		Metrics: []AssetMetricItem{
			{Metric: "cpu_util", Points: []TrendPoint{{Timestamp: 1, Value: 41}, {Timestamp: 2, Value: 55}}},
			{Metric: "mem_util", Points: []TrendPoint{{Timestamp: 1, Value: 60}}},
		},
	}, nil
}

func trendStats(alerts []alertdomain.Alert) *fakeDashboardStats {
	return &fakeDashboardStats{alertCounts: map[string]int64{}, alerts: alerts}
}

func TestTrendsHappyPath(t *testing.T) {
	stats := trendStats([]alertdomain.Alert{
		{ID: "a1", ResourceID: "res-1", ResourceName: "订单服务"},
		{ID: "a2", ResourceID: "res-1"},
		{ID: "a3", ResourceID: "res-2", ResourceName: "数据库"},
	})
	svc := NewTrendsService(stats, &fakeAssetMetricsPort{})
	out, err := svc.GetResourceTrends(context.Background(), "u1", DimensionFilter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out.Resources) != 2 {
		t.Fatalf("want 2 resources got %d", len(out.Resources))
	}
	// res-1 两条活跃告警排第一
	if out.Resources[0].ResourceID != "res-1" || out.Resources[0].ActiveAlerts != 2 {
		t.Fatalf("ranking wrong: %+v", out.Resources)
	}
	// 只取 cpu_util，latest 为末点 55
	if out.Resources[0].LatestValue != 55 {
		t.Fatalf("latest value must be cpu last point 55, got %v", out.Resources[0].LatestValue)
	}
	if len(out.Resources[0].Points) != 2 {
		t.Fatalf("cpu points wrong: %+v", out.Resources[0].Points)
	}
}

func TestTrendsEmptyWhenNoAlerts(t *testing.T) {
	svc := NewTrendsService(trendStats(nil), &fakeAssetMetricsPort{})
	out, _ := svc.GetResourceTrends(context.Background(), "u1", DimensionFilter{})
	if len(out.Resources) != 0 {
		t.Fatalf("quiet platform must yield empty resources")
	}
}

func TestTrendsSkipsResourcelessAlerts(t *testing.T) {
	stats := trendStats([]alertdomain.Alert{{ID: "a1", ResourceID: ""}})
	svc := NewTrendsService(stats, &fakeAssetMetricsPort{})
	out, _ := svc.GetResourceTrends(context.Background(), "u1", DimensionFilter{})
	if len(out.Resources) != 0 {
		t.Fatalf("alerts without resource must not produce trends")
	}
}

func TestTrendsCapAtThree(t *testing.T) {
	var alerts []alertdomain.Alert
	for _, id := range []string{"res-1", "res-2", "res-3", "res-4"} {
		alerts = append(alerts, alertdomain.Alert{ID: "a-" + id, ResourceID: id})
	}
	port := &fakeAssetMetricsPort{}
	svc := NewTrendsService(trendStats(alerts), port)
	out, _ := svc.GetResourceTrends(context.Background(), "u1", DimensionFilter{})
	if len(out.Resources) != 3 {
		t.Fatalf("must cap at 3, got %d", len(out.Resources))
	}
	if port.calls != 3 {
		t.Fatalf("must query exactly 3, got %d", port.calls)
	}
}

func TestTrendsDeterministicRanking(t *testing.T) {
	// 同计数时按资源 ID 字典序保证稳定。
	stats := trendStats([]alertdomain.Alert{
		{ID: "a1", ResourceID: "res-b"},
		{ID: "a2", ResourceID: "res-a"},
	})
	svc := NewTrendsService(stats, &fakeAssetMetricsPort{})
	out, _ := svc.GetResourceTrends(context.Background(), "u1", DimensionFilter{})
	if out.Resources[0].ResourceID != "res-a" {
		t.Fatalf("tie-break must be lexicographic, got %+v", out.Resources)
	}
}

func TestTrendsPerResourceDegradation(t *testing.T) {
	stats := trendStats([]alertdomain.Alert{
		{ID: "a1", ResourceID: "res-1"},
		{ID: "a2", ResourceID: "res-2"},
	})
	port := &fakeAssetMetricsPort{degraded: map[string]string{"res-2": "unmapped_resource_type"}}
	svc := NewTrendsService(stats, port)
	out, _ := svc.GetResourceTrends(context.Background(), "u1", DimensionFilter{})
	var degraded, healthy int
	for _, r := range out.Resources {
		if r.Degraded {
			degraded++
			if r.Reason != "unmapped_resource_type" {
				t.Fatalf("reason must propagate, got %s", r.Reason)
			}
		} else {
			healthy++
		}
	}
	if degraded != 1 || healthy != 1 {
		t.Fatalf("want 1 degraded + 1 healthy, got %d/%d", degraded, healthy)
	}
}

func TestTrendsQueryErrorDegrades(t *testing.T) {
	stats := trendStats([]alertdomain.Alert{{ID: "a1", ResourceID: "res-1"}})
	port := &fakeAssetMetricsPort{err: errors.New("port down")}
	svc := NewTrendsService(stats, port)
	out, _ := svc.GetResourceTrends(context.Background(), "u1", DimensionFilter{})
	if len(out.Resources) != 1 || !out.Resources[0].Degraded || out.Resources[0].Reason != "query_failed" {
		t.Fatalf("query error must degrade resource, got %+v", out.Resources)
	}
}

func TestTrendsNilPortReturnsEmpty(t *testing.T) {
	stats := trendStats([]alertdomain.Alert{{ID: "a1", ResourceID: "res-1"}})
	svc := NewTrendsService(stats, nil)
	out, err := svc.GetResourceTrends(context.Background(), "u1", DimensionFilter{})
	if err != nil {
		t.Fatalf("nil port must degrade to empty not error: %v", err)
	}
	if len(out.Resources) != 0 {
		t.Fatalf("nil port must yield empty resources")
	}
}
