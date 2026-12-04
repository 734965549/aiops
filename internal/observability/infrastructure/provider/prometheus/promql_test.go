package prometheus

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/observability/domain"
)

func TestBuildRangeQuery_Raw(t *testing.T) {
	expr, err := buildRangeQuery(domain.MetricQuery{Metric: "node_cpu_seconds_total"})
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if expr != "node_cpu_seconds_total" {
		t.Fatalf("expr=%q", expr)
	}
}

func TestBuildRangeQuery_DimensionsSortedAndEscaped(t *testing.T) {
	expr, err := buildRangeQuery(domain.MetricQuery{
		Metric:     "http_requests_total",
		Dimensions: map[string]string{"instance": `h"1`, "job": "api"},
	})
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if expr != `http_requests_total{instance="h\"1",job="api"}` {
		t.Fatalf("expr=%q", expr)
	}
}

func TestBuildRangeQuery_AggregatorMapping(t *testing.T) {
	expr, err := buildRangeQuery(domain.MetricQuery{Metric: "mem_bytes", Aggregator: "avg", Period: 300})
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if expr != "avg_over_time(mem_bytes[300s])" {
		t.Fatalf("expr=%q", expr)
	}
}

func TestBuildRangeQuery_RejectsUnsupportedAggregator(t *testing.T) {
	_, err := buildRangeQuery(domain.MetricQuery{Metric: "m", Aggregator: "variance"})
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("err=%v", err)
	}
}

func TestBuildRangeQuery_RejectsNamespace(t *testing.T) {
	_, err := buildRangeQuery(domain.MetricQuery{Metric: "m", Namespace: "SYS.ECS"})
	if err == nil || !strings.Contains(err.Error(), "no namespace") {
		t.Fatalf("err=%v", err)
	}
}

func TestBuildRangeQuery_RejectsInvalidMetricName(t *testing.T) {
	for _, bad := range []string{"", "1abc", "metric;drop", "metric-name"} {
		if _, err := buildRangeQuery(domain.MetricQuery{Metric: bad}); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}
