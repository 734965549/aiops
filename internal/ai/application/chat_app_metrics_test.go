package application

import (
	"context"
	"strings"
	"sync"
	"testing"

	aievidence "github.com/734965549/aiops/internal/ai/evidence"
)

// app.metrics.query 执行器与溯源校验测试（P1-6，design §7.2）。

type fakeAppMetricsPort struct {
	mu     sync.Mutex
	query  ApplicationMetricsCollectQuery
	result *ApplicationMetricsEvidenceResult
	calls  int
}

func (f *fakeAppMetricsPort) CollectApplicationMetrics(_ context.Context, _ string, q ApplicationMetricsCollectQuery) (*ApplicationMetricsEvidenceResult, error) {
	f.mu.Lock()
	f.calls++
	f.query = q
	f.mu.Unlock()
	if f.result != nil {
		return f.result, nil
	}
	return &ApplicationMetricsEvidenceResult{
		Status: EvidenceStatusOK, Metric: q.Metric,
		WorkloadNamespace: q.WorkloadScope.Namespace, WorkloadName: q.WorkloadScope.WorkloadName,
		Series: []ApplicationMetricSeriesStat{
			{Metric: q.Metric, First: 10, Last: 28, Peak: 30, Avg: 20, PointCount: 60},
		},
	}, nil
}

func (f *fakeAppMetricsPort) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func appMetricsTestService(t *testing.T) (*ChatService, *fakePostgresEvidenceStore) {
	t.Helper()
	svc, store := newDiagnosticToolTestService(t)
	if svc.tools != nil {
		if gw, ok := svc.tools.(*fakeChatToolGateway); ok {
			gw.allowed[chatToolAppMetricsQuery] = true
		}
	}
	return svc, store
}

func TestAppMetricsToolCollectsFinalizesAndEnvelops(t *testing.T) {
	svc, store := appMetricsTestService(t)
	port := &fakeAppMetricsPort{}
	svc.SetDiagnosticAppMetrics(port)
	data := provenanceTestData()
	ok := svc.refreshAppMetricsObservation(context.Background(), "user-1", diagnosticTestSession(), data, map[string]any{
		"evidence_id": "ev-wl-1",
		"workload":    map[string]any{"cluster": "cce-prod", "namespace": "payment", "name": "payment-service"},
		"metric":      "hikaricp_connections_active",
		"anchor_time": float64(1765203600),
	})
	if !ok {
		t.Fatalf("expected successful execution: %+v", data.Observations)
	}
	if port.calls != 1 {
		t.Fatalf("port must be called exactly once, got %d", port.calls)
	}
	if port.query.Metric != "hikaricp_connections_active" || port.query.WorkloadScope.WorkloadName != "payment-service" {
		t.Fatalf("query not derived from provenance params: %+v", port.query)
	}
	if port.query.From >= port.query.To || port.query.To-port.query.From != appMetricsDefaultWindowSeconds {
		t.Fatalf("window malformed: %+v", port.query)
	}
	if store.appMetricsCalls != 1 || store.savedAppMetrics == nil || store.savedAppMetrics.EvidenceID == "" {
		t.Fatalf("evidence must be finalized and persisted: %+v", store.savedAppMetrics)
	}
	found := false
	for _, env := range data.EvidenceItems {
		if env.Type == "application_metrics" && env.EvidenceID != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("application_metrics envelope missing")
	}
}

func TestAppMetricsToolRejectsNonWhitelistMetric(t *testing.T) {
	svc, _ := appMetricsTestService(t)
	port := &fakeAppMetricsPort{}
	svc.SetDiagnosticAppMetrics(port)
	data := provenanceTestData()
	ok := svc.refreshAppMetricsObservation(context.Background(), "user-1", diagnosticTestSession(), data, map[string]any{
		"evidence_id": "ev-wl-1",
		"workload":    map[string]any{"namespace": "payment", "name": "payment-service"},
		"metric":      "http_server_requests_seconds",
	})
	if ok {
		t.Fatalf("non-whitelisted metric must not execute")
	}
	if port.calls != 0 {
		t.Fatalf("rejected metric must not reach data plane")
	}
	obs := data.Observations[len(data.Observations)-1]
	if obs.Status != chatObservationStatusInvalidArgument {
		t.Fatalf("observation must record invalid_argument: %+v", obs)
	}
}

func TestAppMetricsToolSkipsUnknownWorkload(t *testing.T) {
	svc, _ := appMetricsTestService(t)
	port := &fakeAppMetricsPort{}
	svc.SetDiagnosticAppMetrics(port)
	data := provenanceTestData()
	ok := svc.refreshAppMetricsObservation(context.Background(), "user-1", diagnosticTestSession(), data, map[string]any{
		"evidence_id": "ev-wl-1",
		"workload":    map[string]any{"namespace": "payment", "name": "unknown-service"},
		"metric":      "hikaricp_connections_active",
	})
	if ok || port.calls != 0 {
		t.Fatalf("unknown workload must not query data plane")
	}
}

func TestAppMetricsProvenanceValidation(t *testing.T) {
	data := provenanceTestData()
	// 合法参数通过。
	if reason := validateToolProvenance(chatToolAppMetricsQuery, map[string]any{
		"evidence_id": "ev-wl-1",
		"workload":    map[string]any{"namespace": "payment", "name": "payment-service"},
		"metric":      "jvm_threads_live_threads",
	}, data); reason != "" {
		t.Fatalf("valid params rejected: %s", reason)
	}
	// 非白名单指标拒绝。
	if reason := validateToolProvenance(chatToolAppMetricsQuery, map[string]any{
		"evidence_id": "ev-wl-1",
		"workload":    map[string]any{"namespace": "payment", "name": "payment-service"},
		"metric":      "process_cpu_usage",
	}, data); !strings.Contains(reason, "whitelist") {
		t.Fatalf("non-whitelisted metric must be rejected: %q", reason)
	}
	// 未解析工作负载拒绝。
	if reason := validateToolProvenance(chatToolAppMetricsQuery, map[string]any{
		"evidence_id": "ev-wl-1",
		"workload":    map[string]any{"namespace": "payment", "name": "fabricated-service"},
		"metric":      "jvm_threads_live_threads",
	}, data); !strings.Contains(reason, "does not appear") {
		t.Fatalf("fabricated workload must be rejected: %q", reason)
	}
	// 缺 metric 拒绝。
	if reason := validateToolProvenance(chatToolAppMetricsQuery, map[string]any{
		"evidence_id": "ev-wl-1",
		"workload":    map[string]any{"namespace": "payment", "name": "payment-service"},
	}, data); !strings.Contains(reason, "metric is required") {
		t.Fatalf("missing metric must be rejected: %q", reason)
	}
}

// 覆盖度：application_metrics 条目按信封检测（P1-6 L8）。
func TestCoverageV2ApplicationMetricsItem(t *testing.T) {
	coverage := evaluatePostgresLongTransactionProfile(gapTestData(&PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1"}))
	item := gapItems(coverage)["application_metrics"]
	if item.Status != EvidenceCoverageOptional || item.GapTool != "app.metrics.query" {
		t.Fatalf("application_metrics without envelope: %+v", item)
	}
	data := gapTestData(&PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1"})
	appendEvidenceEnvelope(data, EvidenceEnvelope{
		EvidenceID: "ev-am", Type: "application_metrics", Status: EvidenceStatusOK,
		Payload: &ApplicationMetricsEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-am"},
	})
	coverage = evaluatePostgresLongTransactionProfile(data)
	item = gapItems(coverage)["application_metrics"]
	if item.Status != EvidenceCoverageOK || item.GapTool != "" || item.EvidenceID != "ev-am" {
		t.Fatalf("application_metrics with ok envelope: %+v", item)
	}
}

// 白名单判定：覆盖 design L8 的连接池/JVM 线程指标族。
func TestApplicationMetricsWhitelist(t *testing.T) {
	for _, name := range []string{"hikaricp_connections_active", "HikariCP_Connections_Pending", "jvm_threads_live_threads", "druid_connections_active"} {
		if !aievidence.ApplicationMetricsWhitelisted(name) {
			t.Errorf("%q must be whitelisted", name)
		}
	}
	for _, name := range []string{"http_server_requests_seconds", "process_cpu_usage", "", "custom_metric"} {
		if aievidence.ApplicationMetricsWhitelisted(name) {
			t.Errorf("%q must not be whitelisted", name)
		}
	}
}
