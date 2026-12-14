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
			{Metric: "cpu_util", Display: "CPU 使用率", Unit: "Percent", Points: []TrendPoint{{Timestamp: 1, Value: 41}, {Timestamp: 2, Value: 55}}},
			{Metric: "mem_util", Display: "内存使用率", Unit: "Percent", Points: []TrendPoint{{Timestamp: 1, Value: 60}}},
			{Metric: "disk_util", Display: "磁盘使用率", Unit: "Percent", Points: []TrendPoint{{Timestamp: 1, Value: 30}}},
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
	// 批次 L4b：series 按 cpu→mem→disk 目录固定序，cpu latest 为末点 55
	series := out.Resources[0].Series
	if len(series) != 3 {
		t.Fatalf("want 3 series entries, got %+v", series)
	}
	if series[0].Metric != "cpu_util" || series[1].Metric != "mem_util" || series[2].Metric != "disk_util" {
		t.Fatalf("series order must follow catalog cpu/mem/disk, got %+v", series)
	}
	if series[0].LatestValue != 55 {
		t.Fatalf("cpu latest must be last point 55, got %v", series[0].LatestValue)
	}
	if len(series[0].Points) != 2 {
		t.Fatalf("cpu points wrong: %+v", series[0].Points)
	}
	if series[0].Unit != "Percent" || series[0].Display == "" {
		t.Fatalf("series must carry unit/display, got %+v", series[0])
	}
}

func TestTrendsSeriesAbsentForUncataloguedMetric(t *testing.T) {
	// 目录缺指标的型别（如 rds 无 disk_util）：条目缺席而非降级——缺席≠查询失败。
	stats := trendStats([]alertdomain.Alert{{ID: "a1", ResourceID: "res-1"}})
	port := &fakeAssetMetricsPort{result: &AssetMetricsResult{
		Metrics: []AssetMetricItem{
			{Metric: "cpu_util", Unit: "Percent", Points: []TrendPoint{{Timestamp: 1, Value: 41}}},
			{Metric: "mem_util", Unit: "Percent", Points: []TrendPoint{{Timestamp: 1, Value: 60}}},
		},
	}}
	svc := NewTrendsService(stats, port)
	out, _ := svc.GetResourceTrends(context.Background(), "u1", DimensionFilter{})
	series := out.Resources[0].Series
	if len(series) != 2 {
		t.Fatalf("uncatalogued disk must be absent not degraded, got %+v", series)
	}
	for _, entry := range series {
		if entry.Metric == "disk_util" {
			t.Fatalf("disk_util must not appear for rds-type catalog")
		}
	}
	if out.Resources[0].Degraded {
		t.Fatalf("partial catalog is not resource-level degradation")
	}
}

func TestTrendsPerMetricDegradationIsolated(t *testing.T) {
	// 单指标查询失败只降级对应 series 条目，资源级保持可用，其它指标不受影响。
	stats := trendStats([]alertdomain.Alert{{ID: "a1", ResourceID: "res-1"}})
	port := &fakeAssetMetricsPort{result: &AssetMetricsResult{
		Metrics: []AssetMetricItem{
			{Metric: "cpu_util", Unit: "Percent", Points: []TrendPoint{{Timestamp: 1, Value: 41}}},
			{Metric: "mem_util", Unit: "Percent", Degraded: true, Reason: "query_failed"},
			{Metric: "disk_util", Unit: "Percent", Points: []TrendPoint{{Timestamp: 1, Value: 30}}},
		},
	}}
	svc := NewTrendsService(stats, port)
	out, _ := svc.GetResourceTrends(context.Background(), "u1", DimensionFilter{})
	res := out.Resources[0]
	if res.Degraded {
		t.Fatalf("per-metric degradation must not degrade the whole resource")
	}
	if len(res.Series) != 3 {
		t.Fatalf("degraded metric still appears as entry, got %+v", res.Series)
	}
	mem := res.Series[1]
	if !mem.Degraded || mem.Reason != "query_failed" || len(mem.Points) != 0 {
		t.Fatalf("mem entry must be degraded with empty points, got %+v", mem)
	}
	if res.Series[0].Degraded || len(res.Series[0].Points) != 1 {
		t.Fatalf("cpu entry must stay healthy, got %+v", res.Series[0])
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
