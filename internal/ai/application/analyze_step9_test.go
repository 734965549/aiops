package application

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

func TestAnalyzeAlertIncludeLogsFalseSkipsLogsAndTrace(t *testing.T) {
	alert := elbTestAlert()
	alert.ApplicationName = "payment-service"
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
	logsPort := &fakeScenarioAppLogPort{}
	tracePort := &fakeScenarioTracePort{}
	topoPort := &fakeScenarioTopologyPort{}
	store := &fakePostgresEvidenceStore{}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: alert}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetPostgresEvidence(nil, store, 0)
	svc.SetObservationEvidencePorts(logsPort, tracePort, topoPort, nil)

	out, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{
		AlertID: alert.ID, IncludeMetrics: true, IncludeLogs: false,
	})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if logsPort.calls != 0 || tracePort.calls != 0 {
		t.Fatalf("include_logs=false must skip log/trace collection: logs=%d trace=%d", logsPort.calls, tracePort.calls)
	}
	if topoPort.calls != 1 {
		t.Fatalf("include_logs=false must still collect topology: calls=%d", topoPort.calls)
	}
	if !containsText(out.EvidenceNotes, "用户未选择日志") {
		t.Fatalf("result must state 用户未选择日志, got %+v", out.EvidenceNotes)
	}
	if out.Diagnosis == nil {
		t.Fatalf("diagnosis missing")
	}
	for _, skipped := range []string{"application_log", "trace"} {
		for _, item := range out.Diagnosis.MissingEvidence {
			if item == skipped {
				t.Fatalf("user-skipped %s must not be reported as missing evidence: %v", skipped, out.Diagnosis.MissingEvidence)
			}
		}
	}
}

func TestAnalyzeAlertIncludeLogsTrueCollectsLogsAndTraces(t *testing.T) {
	alert := elbTestAlert()
	alert.ApplicationName = "payment-service"
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
	logsPort := &fakeScenarioAppLogPort{}
	tracePort := &fakeScenarioTracePort{}
	topoPort := &fakeScenarioTopologyPort{}
	store := &fakePostgresEvidenceStore{}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: alert}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetPostgresEvidence(nil, store, 0)
	svc.SetObservationEvidencePorts(logsPort, tracePort, topoPort, nil)

	out, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{
		AlertID: alert.ID, IncludeMetrics: true, IncludeLogs: true,
	})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if logsPort.calls != 1 || tracePort.calls != 1 {
		t.Fatalf("include_logs=true must collect logs/traces: logs=%d trace=%d", logsPort.calls, tracePort.calls)
	}
	if containsText(out.EvidenceNotes, "用户未选择日志") {
		t.Fatalf("include_logs=true must not carry skipped note: %+v", out.EvidenceNotes)
	}
}

func TestAnalyzeAlertIncludeLogsFalsePostgresQuerySkipsLogs(t *testing.T) {
	alert := rdsConnectionTestAlert()
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
	collector := &fakeMetricCollectorByMetric{}
	port := &fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status: evidence.EvidenceStatusOK, ResourceID: "rds-instance-1",
		Sessions: []PostgresSession{{SessionID: 11, SessionStatus: "active", TransactionExecutionTime: 5, AppName: "order-writer"}},
	}}
	store := &fakePostgresEvidenceStore{}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: alert}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetMetricEvidence(collector)
	svc.SetPostgresEvidence(port, store, 0)

	out, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{
		AlertID: alert.ID, IncludeMetrics: true, IncludeLogs: false,
	})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if port.calls != 1 {
		t.Fatalf("postgres activity still required for metrics scenario: calls=%d", port.calls)
	}
	if !port.query.SkipLogs {
		t.Fatalf("postgres query must skip logs/trace when include_logs=false: %+v", port.query)
	}
	if !containsText(out.EvidenceNotes, "用户未选择日志") {
		t.Fatalf("result must state 用户未选择日志, got %+v", out.EvidenceNotes)
	}
}

func TestBuildDiagnosisUserSkippedLogsNotMissing(t *testing.T) {
	data := &chatContextData{
		Alert: longTransactionTestAlert(),
		Evidence: &MetricEvidenceResult{
			Status: evidence.EvidenceStatusOK,
			Metrics: []MetricEvidence{{
				Namespace: "SYS.RDS", Metric: "oldest_transaction_duration", EvidenceID: "ev-m",
			}},
		},
		Postgres: &PostgresEvidenceResult{
			Status: evidence.EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1",
			Sessions: []PostgresSession{{
				SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 900,
			}},
			LockEvidence: &PostgresLockEvidenceResult{Status: evidence.EvidenceStatusOK, EvidenceID: "ev-lock"},
		},
		Timezone:        "Asia/Shanghai",
		LogsNotSelected: true,
	}
	diagnosis := buildDiagnosis(data)
	if diagnosis == nil {
		t.Fatal("diagnosis missing")
	}
	for _, skipped := range []string{"application_logs", "postgres_db_log"} {
		for _, item := range diagnosis.MissingEvidence {
			if item == skipped {
				t.Fatalf("user-skipped %s must not be missing: %v", skipped, diagnosis.MissingEvidence)
			}
		}
	}
	coverage := diagnosis.Coverage
	if coverage == nil {
		t.Fatal("postgres coverage missing")
	}
	seen := map[string]EvidenceCoverageItem{}
	for _, item := range coverage.Items {
		seen[item.Evidence] = item
	}
	for _, key := range []string{"application_logs", "call_chain_trace", "postgres_db_logs", "session_end"} {
		item, ok := seen[key]
		if !ok {
			t.Fatalf("coverage item %s missing: %+v", key, coverage.Items)
		}
		if item.Status != EvidenceCoverageNotApplicable {
			t.Fatalf("%s status = %s, want not_applicable (user skipped logs): %+v", key, item.Status, item)
		}
		if !strings.Contains(item.Reason, "用户未选择日志") {
			t.Fatalf("%s reason = %q, want 用户未选择日志", key, item.Reason)
		}
		if item.GapCode != "" || item.GapTool != "" {
			t.Fatalf("%s must not carry a gap code/tool when user skipped logs: %+v", key, item)
		}
	}
	if coverage.ApplicationCause != nil {
		for _, missing := range coverage.ApplicationCause.Missing {
			if missing == "call_chain_trace_or_application_logs" || missing == "session_end" {
				t.Fatalf("user-skipped logs must not count as application cause missing: %+v", coverage.ApplicationCause)
			}
		}
	}
}

func TestAnalyzeAlertTimeRangeAppliesToEvidenceQueries(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}
	fixedNow := time.Date(2026, 12, 27, 10, 0, 0, 0, loc)
	wantFrom := time.Date(2026, 12, 26, 14, 0, 0, 0, loc).Unix()
	wantTo := time.Date(2026, 12, 26, 16, 0, 0, 0, loc).Unix()

	t.Run("metric query", func(t *testing.T) {
		invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
		collector := &fakeMetricCollectorByMetric{}
		svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: evidenceTestAlert()}, invoker, "provider-1", NoopAuditRecorder{})
		svc.now = func() time.Time { return fixedNow }
		svc.SetTimezone("Asia/Shanghai")
		svc.SetMetricEvidence(collector)
		svc.SetEvidenceSnapshots(&fakeEvidenceSnapshotStore{}, 0)

		if _, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{
			AlertID: "a1", TimeRange: "昨天 14:00-16:00", IncludeMetrics: true, IncludeLogs: true,
		}); err != nil {
			t.Fatalf("analyze: %v", err)
		}
		found := false
		for _, q := range collector.queries {
			if q.Metric == "cpu_util" && q.From == wantFrom && q.To == wantTo {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("main metric query with window %d..%d not found: %+v", wantFrom, wantTo, collector.queries)
		}
		window, _ := invoker.captured.Payload["analysis_window"].(map[string]any)
		if window == nil || window["from"] != wantFrom || window["to"] != wantTo {
			t.Fatalf("payload analysis_window = %#v, want from=%d to=%d", window, wantFrom, wantTo)
		}
	})

	t.Run("30m duration", func(t *testing.T) {
		invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
		collector := &fakeMetricCollectorByMetric{}
		svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: evidenceTestAlert()}, invoker, "provider-1", NoopAuditRecorder{})
		svc.now = func() time.Time { return fixedNow }
		svc.SetTimezone("Asia/Shanghai")
		svc.SetMetricEvidence(collector)
		svc.SetEvidenceSnapshots(&fakeEvidenceSnapshotStore{}, 0)

		if _, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{
			AlertID: "a1", TimeRange: "30m", IncludeMetrics: true, IncludeLogs: true,
		}); err != nil {
			t.Fatalf("analyze: %v", err)
		}
		for _, q := range collector.queries {
			if q.Metric == "cpu_util" && q.From == fixedNow.Unix()-1800 && q.To == fixedNow.Unix() {
				return
			}
		}
		t.Fatalf("30m main metric query window not found: %+v", collector.queries)
	})

	t.Run("scenario logs and trace", func(t *testing.T) {
		alert := elbTestAlert()
		alert.ApplicationName = "payment-service"
		invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
		logsPort := &fakeScenarioAppLogPort{}
		tracePort := &fakeScenarioTracePort{}
		topoPort := &fakeScenarioTopologyPort{}
		svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: alert}, invoker, "provider-1", NoopAuditRecorder{})
		svc.now = func() time.Time { return fixedNow }
		svc.SetTimezone("Asia/Shanghai")
		svc.SetPostgresEvidence(nil, &fakePostgresEvidenceStore{}, 0)
		svc.SetObservationEvidencePorts(logsPort, tracePort, topoPort, nil)

		if _, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{
			AlertID: alert.ID, TimeRange: "昨天 14:00-16:00", IncludeLogs: true,
		}); err != nil {
			t.Fatalf("analyze: %v", err)
		}
		if logsPort.query.From != wantFrom || logsPort.query.To != wantTo {
			t.Fatalf("log query window = %d..%d, want %d..%d", logsPort.query.From, logsPort.query.To, wantFrom, wantTo)
		}
		if tracePort.query.From != wantFrom || tracePort.query.To != wantTo {
			t.Fatalf("trace query window = %d..%d, want %d..%d", tracePort.query.From, tracePort.query.To, wantFrom, wantTo)
		}
	})

	t.Run("postgres query", func(t *testing.T) {
		alert := rdsConnectionTestAlert()
		invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
		collector := &fakeMetricCollectorByMetric{}
		port := &fakePostgresEvidencePort{result: &PostgresEvidenceResult{
			Status: evidence.EvidenceStatusOK, ResourceID: "rds-instance-1",
			Sessions: []PostgresSession{{SessionID: 11, SessionStatus: "active", TransactionExecutionTime: 5}},
		}}
		store := &fakePostgresEvidenceStore{}
		svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: alert}, invoker, "provider-1", NoopAuditRecorder{})
		svc.now = func() time.Time { return fixedNow }
		svc.SetTimezone("Asia/Shanghai")
		svc.SetMetricEvidence(collector)
		svc.SetPostgresEvidence(port, store, 0)

		if _, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{
			AlertID: alert.ID, TimeRange: "昨天 14:00-16:00", IncludeMetrics: true, IncludeLogs: true,
		}); err != nil {
			t.Fatalf("analyze: %v", err)
		}
		if port.query.From != wantFrom || port.query.To != wantTo {
			t.Fatalf("postgres query window = %d..%d, want %d..%d", port.query.From, port.query.To, wantFrom, wantTo)
		}
	})
}

type deadlineCaptureAnalyzeCollector struct {
	*fakeEvidenceCollector
	mu        sync.Mutex
	deadline  time.Time
	hasCutoff bool
}

func (f *deadlineCaptureAnalyzeCollector) Collect(ctx context.Context, userID string, q MetricEvidenceQuery) (*MetricEvidenceResult, error) {
	deadline, hasCutoff := ctx.Deadline()
	f.mu.Lock()
	f.deadline, f.hasCutoff = deadline, hasCutoff
	f.mu.Unlock()
	return f.fakeEvidenceCollector.Collect(ctx, userID, q)
}

func (f *deadlineCaptureAnalyzeCollector) deadlineInfo() (time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.deadline, f.hasCutoff
}

func TestAnalyzeAlertEvidenceChainBudgetBoundsCollectorContext(t *testing.T) {
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
	base := &fakeEvidenceCollector{result: &MetricEvidenceResult{Status: evidence.EvidenceStatusOK}}
	capture := &deadlineCaptureAnalyzeCollector{fakeEvidenceCollector: base}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: evidenceTestAlert()}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetMetricEvidence(capture)
	svc.SetEvidenceSnapshots(&fakeEvidenceSnapshotStore{}, 0)
	svc.SetEvidenceChainBudget(5 * time.Second)

	start := time.Now()
	if _, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{
		AlertID: "a1", IncludeMetrics: true, IncludeLogs: true,
	}); err != nil {
		t.Fatalf("analyze: %v", err)
	}
	deadline, ok := capture.deadlineInfo()
	if !ok {
		t.Fatal("collector context must carry evidence chain deadline")
	}
	remaining := deadline.Sub(start)
	if remaining < 4*time.Second || remaining > 6*time.Second {
		t.Fatalf("chain budget deadline should be ~5s, got %v", remaining)
	}
}

func TestAnalyzeAlertEvidenceChainBudgetDefaultsTo90Seconds(t *testing.T) {
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
	base := &fakeEvidenceCollector{result: &MetricEvidenceResult{Status: evidence.EvidenceStatusOK}}
	capture := &deadlineCaptureAnalyzeCollector{fakeEvidenceCollector: base}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: evidenceTestAlert()}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetMetricEvidence(capture)
	svc.SetEvidenceSnapshots(&fakeEvidenceSnapshotStore{}, 0)

	start := time.Now()
	if _, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{
		AlertID: "a1", IncludeMetrics: true, IncludeLogs: true,
	}); err != nil {
		t.Fatalf("analyze: %v", err)
	}
	deadline, ok := capture.deadlineInfo()
	if !ok {
		t.Fatal("collector context must carry default chain deadline")
	}
	remaining := deadline.Sub(start)
	if remaining < 80*time.Second || remaining > 90*time.Second+2*time.Second {
		t.Fatalf("default chain budget deadline should be ~90s, got %v", remaining)
	}
}

func containsText(items []string, want string) bool {
	for _, item := range items {
		if strings.Contains(item, want) {
			return true
		}
	}
	return false
}
