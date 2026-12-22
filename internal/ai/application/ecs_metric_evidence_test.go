package application

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/734965549/aiops/internal/ai/toolgateway"
)

func TestDeriveMetricEvidenceQueryNormalizesECSAgentMetricIdentity(t *testing.T) {
	alert := evidenceTestAlert()
	alert.Labels["ces_namespace"] = "AGT.ECS"
	alert.Labels["metric_name"] = "mem_usedpercent"
	alert.Annotations["ces_period_s"] = "60"
	q, skip := deriveMetricEvidenceQuery(alert)
	if skip != "" {
		t.Fatalf("unexpected skip: %s", skip)
	}
	if q.Namespace != "AGT.ECS" || q.Metric != "mem_usedPercent" {
		t.Fatalf("agent metric identity not canonicalized: %+v", q)
	}
	if q.Period != 60 {
		t.Fatalf("short agent window must honor rule period 60, got %d", q.Period)
	}

	alert.Labels["metric_name"] = "mem_util"
	q, _ = deriveMetricEvidenceQuery(alert)
	if q.Metric != "mem_usedPercent" {
		t.Fatalf("AGT mem_util alias must map to mem_usedPercent: %+v", q)
	}

	alert.Labels["ces_namespace"] = "SYS.ECS"
	alert.Labels["metric_name"] = "disk_usedPercent"
	q, _ = deriveMetricEvidenceQuery(alert)
	if q.Namespace != "AGT.ECS" || q.Metric != "disk_usedPercent" {
		t.Fatalf("SYS/AGT metric namespace mismatch must be corrected: %+v", q)
	}

	alert.Labels["ces_namespace"] = "agt.ecs"
	alert.Labels["metric_name"] = "mem_util"
	q, _ = deriveMetricEvidenceQuery(alert)
	if q.Namespace != "AGT.ECS" || q.Metric != "mem_usedPercent" {
		t.Fatalf("ECS namespace case must canonicalize with metric identity: %+v", q)
	}
}

func TestFitEvidencePeriodKeepsLongWindowsQueryable(t *testing.T) {
	if got := fitEvidencePeriod(60, 70*60); got != 60 {
		t.Fatalf("short agent window period = %d, want 60", got)
	}
	if got := fitEvidencePeriod(60, int64(evidenceMaxWindow)); got != 1200 {
		t.Fatalf("long evidence window must upscale to 1200s, got %d", got)
	}
	if got := fitEvidencePeriod(300, 70*60); got != 300 {
		t.Fatalf("short SYS window period = %d, want 300", got)
	}
}

func TestEvidenceQueryPeriodTreatsCESPeriodOneAsRawPeriodEnum(t *testing.T) {
	annotations := map[string]any{"ces_period_s": "1"}
	if got := evidenceQueryPeriod(annotations, 70*60, "AGT.ECS"); got != 60 {
		t.Fatalf("AGT raw-period alert should prefer 60s, got %d", got)
	}
	if got := evidenceQueryPeriod(annotations, 70*60, "SYS.ECS"); got != 300 {
		t.Fatalf("SYS ECS raw-period alert should prefer 300s instead of slicing empty 60s buckets, got %d", got)
	}
}

func TestDeriveResourceSaturationQueriesECSCompanions(t *testing.T) {
	alert := evidenceTestAlert()
	alert.Labels["mount_point"] = "/var/lib/docker" // 告警主指标维度不得泄漏到实例级伴随指标
	specs := scenarioCompanionSpecs(alert)
	queries, skip := deriveResourceSaturationQueries(alert, specs)
	if skip != "" {
		t.Fatalf("unexpected skip: %s", skip)
	}
	if len(queries) != 7 {
		t.Fatalf("companion query count = %d, want 7: %+v", len(queries), queries)
	}
	byMetric := map[string]MetricEvidenceQuery{}
	for _, q := range queries {
		byMetric[q.Metric] = q
		if len(q.Dimensions) != 1 || q.Dimensions["instance_id"] != "i-1" {
			t.Fatalf("companion dimensions must be instance-only: %+v", q)
		}
		if q.Threshold != nil || q.Operator != "" {
			t.Fatalf("companion must not inherit alert threshold/operator: %+v", q)
		}
	}
	if q := byMetric["mem_usedPercent"]; q.Namespace != "AGT.ECS" || q.Period != 60 {
		t.Fatalf("agent memory companion query wrong: %+v", q)
	}
	if q := byMetric["cpu_usage_iowait"]; q.Namespace != "AGT.ECS" || q.Period != 60 {
		t.Fatalf("io wait companion query wrong: %+v", q)
	}
	if q := byMetric["network_vm_connections"]; q.Namespace != "SYS.ECS" || q.Period != 300 {
		t.Fatalf("network companion query wrong: %+v", q)
	}
}

func TestDeriveResourceSaturationQueriesSkipsECSCompanionWithoutInstanceDimension(t *testing.T) {
	alert := evidenceTestAlert()
	delete(alert.Labels, "instance_id")
	alert.Labels["mount_point"] = "/var/lib/docker" // 保持主指标查询可推导，但实例级伴随维度不可定位
	specs := scenarioCompanionSpecs(alert)
	queries, skip := deriveResourceSaturationQueries(alert, specs)
	if skip != "" {
		t.Fatalf("unexpected skip: %s", skip)
	}
	if len(queries) != 0 {
		t.Fatalf("companions without instance dimension must be skipped, got %+v", queries)
	}
}

type queryEchoEvidenceCollector struct {
	mu      sync.Mutex
	queries []MetricEvidenceQuery
}

func (f *queryEchoEvidenceCollector) Collect(_ context.Context, _ string, q MetricEvidenceQuery) (*MetricEvidenceResult, error) {
	f.mu.Lock()
	f.queries = append(f.queries, q)
	f.mu.Unlock()
	unit := "%"
	if strings.HasPrefix(q.Metric, "network_vm_bandwidth") || strings.HasPrefix(q.Metric, "disk_") && strings.HasSuffix(q.Metric, "bytes_rate") {
		unit = "Byte/s"
	}
	if q.Metric == "network_vm_connections" {
		unit = "Count"
	}
	return &MetricEvidenceResult{
		Status: EvidenceStatusOK,
		Metrics: []MetricEvidence{{
			Namespace: q.Namespace, Metric: q.Metric, Unit: unit,
			Points: [][2]float64{{float64(q.To), 42}},
		}},
	}, nil
}

func (f *queryEchoEvidenceCollector) hasMetricQuery(metric string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, q := range f.queries {
		if q.Metric == metric {
			return true
		}
	}
	return false
}

func TestAnalyzeServiceECSHostCollectsCompanionsAndPeriodicity(t *testing.T) {
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
	collector := &queryEchoEvidenceCollector{}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: evidenceTestAlert()}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetMetricEvidence(collector)
	svc.SetEvidenceSnapshots(&fakeEvidenceSnapshotStore{}, 0)

	_, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{AlertID: "a1", IncludeMetrics: true})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	for _, metric := range []string{"cpu_util", "mem_usedPercent", "cpu_usage_iowait", "network_vm_connections"} {
		if !collector.hasMetricQuery(metric) {
			t.Fatalf("metric %s was not collected: %+v", metric, collector.queries)
		}
	}
	if _, ok := invoker.captured.Payload["resource_saturation"].(*MetricEvidenceResult); !ok {
		t.Fatalf("resource_saturation payload missing: %+v", invoker.captured.Payload)
	}
	periodicity, ok := invoker.captured.Payload["metric_periodicity"].(*MetricEvidenceResult)
	if !ok || periodicity.Status != EvidenceStatusOK || periodicity.Period != metricPeriodicityPeriodSeconds {
		t.Fatalf("metric_periodicity payload missing/wrong: %#v", invoker.captured.Payload["metric_periodicity"])
	}
	if !strings.Contains(invoker.captured.UserPrompt, `"metric_periodicity"`) {
		t.Fatalf("metric periodicity must enter model user prompt: %s", invoker.captured.UserPrompt[:min(len(invoker.captured.UserPrompt), 300)])
	}
}
