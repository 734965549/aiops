package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/scenario/ecsproc"
	"github.com/734965549/aiops/internal/ai/scenario/obs"
	"github.com/734965549/aiops/internal/ai/scenario/rdsinst"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

func TestNewScenarioGapToolsAndEvidencePlans(t *testing.T) {
	for name, plan := range map[string][]engine.EvidenceRequirement{
		"rdsinst": rdsinst.New().EvidencePlan(engine.DiagnosisSubject{}),
		"ecsproc": ecsproc.New().EvidencePlan(engine.DiagnosisSubject{}),
		"obs":     obs.New().EvidencePlan(engine.DiagnosisSubject{}),
	} {
		for _, req := range plan {
			if req.GapTool == "" {
				continue
			}
			if _, ok := lookupChatTool(req.GapTool); !ok {
				t.Fatalf("%s declares unregistered gap tool %q", name, req.GapTool)
			}
		}
	}
}

type fakeScenarioAppLogPort struct {
	calls  int
	query  ApplicationLogCollectQuery
	result *ApplicationLogEvidenceResult
}

func (f *fakeScenarioAppLogPort) CollectApplicationLogs(_ context.Context, _ string, q ApplicationLogCollectQuery) (*ApplicationLogEvidenceResult, error) {
	f.calls++
	f.query = q
	if f.result != nil {
		return f.result, nil
	}
	return &ApplicationLogEvidenceResult{
		Status: EvidenceStatusOK,
		Entries: []ApplicationLogEntry{{
			Timestamp: "2026-12-22T10:00:00+08:00", Severity: "ERROR", Service: "payment-service", BodySummary: "upstream timeout",
		}},
	}, nil
}

type fakeScenarioTracePort struct {
	calls  int
	query  TraceEvidenceCollectQuery
	result *TraceEvidenceResult
}

func (f *fakeScenarioTracePort) CollectTraces(_ context.Context, _ string, q TraceEvidenceCollectQuery) (*TraceEvidenceResult, error) {
	f.calls++
	f.query = q
	if f.result != nil {
		return f.result, nil
	}
	return &TraceEvidenceResult{
		Status: EvidenceStatusOK,
		Spans: []TraceDBSpan{{
			TraceID: "tr-1", SpanID: "sp-1", Service: "payment-service", Operation: "POST /pay",
			StartUnix: 1700000000, DurationMS: 1200, Error: true,
			ServerAddressMatch: "service_scope", Corroboration: "service_name_only",
		}},
	}, nil
}

type fakeScenarioTopologyPort struct {
	calls  int
	query  TopologyGetQuery
	result *TopologyGetResult
}

func (f *fakeScenarioTopologyPort) Get(_ context.Context, _ string, q TopologyGetQuery) (*TopologyGetResult, error) {
	f.calls++
	f.query = q
	if f.result != nil {
		return f.result, nil
	}
	return &TopologyGetResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-topo-1",
		Nodes: []TopologyGetNode{{NodeID: "n1", Name: "payment-service", Type: "service"}},
		Edges: []TopologyGetEdge{{From: "n1", To: "n2", CallCount: 10}},
	}, nil
}

func TestAnalyzeAlertELBAutoPrefetchesApplicationLogsTraceTopology(t *testing.T) {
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

	out, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{AlertID: alert.ID, IncludeLogs: true})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if logsPort.calls != 1 || tracePort.calls != 1 || topoPort.calls != 1 {
		t.Fatalf("expected logs/trace/topology prefetch once: logs=%d trace=%d topo=%d", logsPort.calls, tracePort.calls, topoPort.calls)
	}
	if logsPort.query.ServiceCandidates == nil || len(logsPort.query.ServiceCandidates) == 0 {
		t.Fatalf("logs query must carry service candidates: %+v", logsPort.query)
	}
	if !tracePort.query.ServiceScope {
		t.Fatalf("auto trace prefetch must use ServiceScope mode: %+v", tracePort.query)
	}
	if store.appLogCalls != 1 || store.traceCalls != 1 {
		t.Fatalf("logs/trace evidence must be finalized and persisted: %d/%d", store.appLogCalls, store.traceCalls)
	}
	if invoker.captured.Payload["application_log"] == nil || invoker.captured.Payload["trace"] == nil || invoker.captured.Payload["topology"] == nil {
		t.Fatalf("provider payload missing prefetched evidence: %#v", invoker.captured.Payload)
	}
	for _, key := range []string{`"application_log"`, `"trace"`, `"topology"`} {
		if !strings.Contains(invoker.captured.UserPrompt, key) {
			t.Fatalf("analysis user prompt missing %s: %s", key, invoker.captured.UserPrompt)
		}
	}
	if out.Diagnosis == nil {
		t.Fatalf("diagnosis missing")
	}
	for _, absent := range []string{"application_log", "trace", "topology"} {
		for _, item := range out.Diagnosis.MissingEvidence {
			if item == absent {
				t.Fatalf("%s must be satisfied by prefetch, still missing: %v", absent, out.Diagnosis.MissingEvidence)
			}
		}
	}
	foundRef := false
	for _, ref := range out.References {
		if strings.Contains(ref, "ev-topo-1") {
			foundRef = true
		}
	}
	if !foundRef {
		t.Fatalf("topology evidence reference missing: %v", out.References)
	}
}

func TestAnalyzeAlertRDSConnectionAutoPrefetchesParametersAndAppMetrics(t *testing.T) {
	alert := rdsConnectionTestAlert()
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
	collector := &fakeMetricCollectorByMetric{results: map[string]*MetricEvidenceResult{
		"rds083_conn_usage": rdsMetricFixture("rds083_conn_usage", "%", 70, 92.5, 88),
	}}
	store := &fakePostgresEvidenceStore{}
	postgresPort := &fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status: EvidenceStatusOK,
		Sessions: []PostgresSession{
			{SessionID: 11, SampleTime: "2023-11-14T22:00:00Z", SessionStatus: "active", TransactionExecutionTime: 5, AppName: "order-writer"},
		},
		WorkloadResolutionEvidence: &WorkloadResolutionEvidenceResult{
			Status: EvidenceStatusOK,
			Resolutions: []WorkloadResolution{{
				PID: 11, Granularity: "workload", Namespace: "payment",
				WorkloadKind: "Deployment", WorkloadName: "payment-service", PodName: "payment-service-abc",
			}},
		},
	}}
	rdsParamsPort := &fakeRDSParametersPort{result: &RDSParametersEvidenceResult{
		Status: EvidenceStatusOK, InstanceID: "rds-instance-1",
		Parameters: []RDSParameterValue{{Name: "max_connections", Value: "200"}},
	}}
	appMetricsPort := &fakeAppMetricsPort{}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: alert}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetMetricEvidence(collector)
	svc.SetPostgresEvidence(postgresPort, store, 0)
	svc.SetRDSParameters(rdsParamsPort)
	svc.SetApplicationMetrics(appMetricsPort)

	out, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{AlertID: alert.ID, IncludeMetrics: true})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if rdsParamsPort.query.InstanceID != "rds-instance-1" {
		t.Fatalf("rds parameters query wrong: %+v", rdsParamsPort.query)
	}
	if store.rdsParamsCalls != 1 || store.appMetricsCalls != len(scenarioAutoApplicationMetrics) {
		t.Fatalf("expected auto persisted params+app metrics: params=%d metrics=%d", store.rdsParamsCalls, store.appMetricsCalls)
	}
	if appMetricsPort.Calls() != len(scenarioAutoApplicationMetrics) {
		t.Fatalf("app metrics prefetch calls = %d, want %d", appMetricsPort.Calls(), len(scenarioAutoApplicationMetrics))
	}
	if invoker.captured.Payload["rds_parameters"] == nil || invoker.captured.Payload["application_metrics"] == nil {
		t.Fatalf("provider payload missing params/app metrics: %#v", invoker.captured.Payload)
	}
	for _, key := range []string{`"rds_parameters"`, `"application_metrics"`} {
		if !strings.Contains(invoker.captured.UserPrompt, key) {
			t.Fatalf("analysis user prompt missing %s", key)
		}
	}
	for _, absent := range []string{"rds_parameters", "application_metrics"} {
		for _, item := range out.Diagnosis.MissingEvidence {
			if item == absent {
				t.Fatalf("%s must be satisfied by prefetch, still missing: %v", absent, out.Diagnosis.MissingEvidence)
			}
		}
	}
}

func TestChatFirstTurnAutoPrefetchesScenarioObservabilityEvidence(t *testing.T) {
	template := elbTestAlert()
	svc, repo, tools, _, _, _ := newChatTestServiceForAlert(t, template)
	tools.allowed[chatToolLogsQuery] = true
	tools.allowed[chatToolTraceQuery] = true
	tools.allowed[chatToolTopologyGet] = true
	logsPort := &fakeScenarioAppLogPort{}
	tracePort := &fakeScenarioTracePort{}
	topoPort := &fakeScenarioTopologyPort{}
	store := &fakePostgresEvidenceStore{}
	svc.SetDiagnosticToolPorts(nil, tracePort, logsPort)
	svc.topologyGet = topoPort
	svc.postgresStore = store
	session := seedChatSession(t, repo, "user-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})
	data := svc.gatherContext(context.Background(), "user-1", &session, "msg-1", chatConversationModeDiagnostic)
	if logsPort.calls != 1 || tracePort.calls != 1 || topoPort.calls != 1 {
		t.Fatalf("chat prefetch calls mismatch: logs=%d trace=%d topo=%d", logsPort.calls, tracePort.calls, topoPort.calls)
	}
	types := map[string]bool{}
	for _, env := range data.EvidenceItems {
		if env.Status == EvidenceStatusOK && env.EvidenceID != "" {
			types[env.Type] = true
		}
	}
	for _, want := range []string{"application_log", "trace", "topology"} {
		if !types[want] {
			t.Fatalf("chat context missing %s envelope with evidence_id: %+v", want, data.EvidenceItems)
		}
	}
	obsCodes := map[string]bool{}
	for _, obs := range data.Observations {
		if obs.EvidenceID != "" {
			obsCodes[obs.ToolCode] = true
		}
	}
	for _, want := range []string{chatToolLogsQuery, chatToolTraceQuery, chatToolTopologyGet} {
		if !obsCodes[want] {
			t.Fatalf("chat observations missing %s with evidence_id: %+v", want, data.Observations)
		}
	}
}
