package application

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

func rdsConnectionTestAlert() *AlertContext {
	return &AlertContext{
		ID: "a-rds-conn", Name: "RDS 连接使用率过高", Severity: "p1", Status: "firing",
		ResourceType: "rds", ResourceName: "aurora_test_postgresql_0001",
		Labels: map[string]string{
			"account_id": "acc-1", "region": "cn-north-4", "project_id": "p-1",
			"record_id": "r-rds-1", "alarm_id": "al-rds-conn", "rule_name": "rds-conn-rule",
			"ces_namespace": "SYS.RDS", "metric_name": "rds083_conn_usage",
			"cloud_resource_id": "rds-instance-1", "rds_instance_id": "rds-instance-1",
		},
		Annotations: map[string]any{
			"ces_filter": "max", "ces_threshold": "80", "ces_operator": ">",
		},
		FirstSeenAt: 1700000000, LastSeenAt: 1700000600,
	}
}

type fakeMetricCollectorByMetric struct {
	mu      sync.Mutex
	results map[string]*MetricEvidenceResult
	queries []MetricEvidenceQuery
}

func (f *fakeMetricCollectorByMetric) Collect(_ context.Context, _ string, q MetricEvidenceQuery) (*MetricEvidenceResult, error) {
	f.mu.Lock()
	f.queries = append(f.queries, q)
	result := f.results[q.Metric]
	f.mu.Unlock()
	if result != nil {
		out := cloneMetricEvidenceResult(result)
		for i := range out.Metrics {
			out.Metrics[i].Threshold = q.Threshold
			out.Metrics[i].Operator = q.Operator
		}
		return out, nil
	}
	return &MetricEvidenceResult{Status: EvidenceStatusOK}, nil
}

func (f *fakeMetricCollectorByMetric) hasMetricQuery(metric string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, query := range f.queries {
		if query.Metric == metric {
			return true
		}
	}
	return false
}

func rdsMetricFixture(metric, unit string, values ...float64) *MetricEvidenceResult {
	points := make([][2]float64, 0, len(values))
	for i, value := range values {
		points = append(points, [2]float64{1700000000 + float64(i*300), value})
	}
	first := values[0]
	last := values[len(values)-1]
	peak := values[0]
	for _, value := range values {
		if value > peak {
			peak = value
		}
	}
	return &MetricEvidenceResult{
		Status: EvidenceStatusOK,
		Metrics: []MetricEvidence{{
			Namespace: "SYS.RDS", Metric: metric, Unit: unit, Points: points,
			First: &first, Peak: &peak, Last: &last,
		}},
	}
}

func TestAnalyzeAlertRDSConnectionCollectsScenarioEvidenceAndClassifies(t *testing.T) {
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
	collector := &fakeMetricCollectorByMetric{results: map[string]*MetricEvidenceResult{
		"rds083_conn_usage":            rdsMetricFixture("rds083_conn_usage", "%", 70, 92.5, 88),
		"rds001_cpu_util":              rdsMetricFixture("rds001_cpu_util", "%", 20, 30, 25),
		"rds002_mem_util":              rdsMetricFixture("rds002_mem_util", "%", 50, 55, 52),
		"disk_io_usage":                rdsMetricFixture("disk_io_usage", "%", 10, 18, 12),
		"rds042_database_connections":  rdsMetricFixture("rds042_database_connections", "count", 90, 140, 132),
		"active_connections":           rdsMetricFixture("active_connections", "count", 10, 35, 22),
		"rds054_disk_util":             rdsMetricFixture("rds054_disk_util", "%", 40, 41, 40),
		"rds077_replication_delay_sec": rdsMetricFixture("rds077_replication_delay_sec", "s", 0, 1, 0),
	}}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: rdsConnectionTestAlert()}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetMetricEvidence(collector)
	svc.SetEvidenceSnapshots(&fakeEvidenceSnapshotStore{}, 0)
	postgresPort := &fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status: EvidenceStatusOK,
		Sessions: []PostgresSession{
			{SessionID: 11, SampleTime: "2023-11-14T22:00:00Z", SessionStatus: "active", TransactionExecutionTime: 5, AppName: "order-writer"},
			{SessionID: 12, SampleTime: "2023-11-14T22:00:00Z", SessionStatus: "idle in transaction", TransactionExecutionTime: 300, AppName: "report-worker"},
			{SessionID: 13, SampleTime: "2023-11-14T22:00:00Z", SessionStatus: "idle", TransactionExecutionTime: 0, AppName: "order-writer"},
		},
	}}
	svc.SetPostgresEvidence(postgresPort, &fakePostgresEvidenceStore{}, 0)

	out, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{AlertID: "a-rds-conn", IncludeMetrics: true, IncludeLogs: true})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if postgresPort.calls != 1 || postgresPort.query.InstanceID != "rds-instance-1" {
		t.Fatalf("scenario EvidencePlan must trigger postgres collection: calls=%d query=%+v", postgresPort.calls, postgresPort.query)
	}
	for _, metric := range []string{"rds083_conn_usage", "rds001_cpu_util", "rds002_mem_util", "disk_io_usage", "rds042_database_connections", "active_connections"} {
		if !collector.hasMetricQuery(metric) {
			t.Fatalf("companion metric %s was not collected: %+v", metric, collector.queries)
		}
	}
	postgresPayload, ok := invoker.captured.Payload["postgres_activity"].(*PostgresEvidenceResult)
	if !ok {
		t.Fatalf("provider payload missing postgres activity: %#v", invoker.captured.Payload)
	}
	if !strings.Contains(invoker.captured.SystemPrompt, "连接使用率升高是状态不是根因") {
		t.Fatalf("analyze system prompt must carry rdsconn scenario constraints: %s", invoker.captured.SystemPrompt)
	}
	if _, ok := invoker.captured.Payload["resource_saturation"].(*MetricEvidenceResult); !ok {
		t.Fatalf("provider payload missing companion resource saturation: %#v", invoker.captured.Payload)
	}
	if out.Diagnosis == nil {
		t.Fatalf("diagnosis missing: %+v", out)
	}
	if out.Diagnosis.scenario != DiagnosisScenarioRDSConnection {
		t.Fatalf("diagnosis scenario = %q, want %q", out.Diagnosis.scenario, DiagnosisScenarioRDSConnection)
	}
	if out.Diagnosis.RootCause.Code != "rds_connection_saturation" || out.Diagnosis.RootCause.Status != "confirmed" {
		t.Fatalf("connection saturation must classify confirmed: %+v", out.Diagnosis.RootCause)
	}
	if !strings.Contains(out.Diagnosis.RootCause.Statement, "连接使用率升高是状态") {
		t.Fatalf("root cause statement must keep saturation semantics: %s", out.Diagnosis.RootCause.Statement)
	}
	foundBreach, foundSessionFact := false, false
	for _, fact := range out.Diagnosis.Facts {
		if strings.Contains(fact.Statement, "rds083_conn_usage") && strings.Contains(fact.Statement, "92.5") {
			foundBreach = true
		}
		if strings.Contains(fact.Statement, "active=1") && strings.Contains(fact.Statement, "idle in transaction=1") {
			foundSessionFact = true
		}
	}
	if !foundBreach || !foundSessionFact {
		t.Fatalf("connection/session facts missing: %+v", out.Diagnosis.Facts)
	}
	for _, missing := range []string{"rds_parameters", "application_metrics", "application_log", "trace"} {
		found := false
		for _, item := range out.Diagnosis.MissingEvidence {
			if item == missing {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing evidence %s not reported: %+v", missing, out.Diagnosis.MissingEvidence)
		}
	}
	if len(out.Recommendations) == 0 || len(out.RecommendationItems) == 0 {
		t.Fatalf("platform recommendations must fill empty model output: %+v", out)
	}
	postgresReference := "observability evidence " + postgresPayload.EvidenceID
	foundPostgresReference := false
	for _, reference := range out.References {
		if reference == postgresReference {
			foundPostgresReference = true
		}
	}
	if !foundPostgresReference {
		t.Fatalf("analyze references must expose collected postgres evidence %q: %+v", postgresReference, out.References)
	}
	if out.RecommendationItems[0].SourceType != RecommendationSourcePlatformRule || out.RecommendationItems[0].SourceID != "rdsconn.v1" {
		t.Fatalf("platform recommendation source not annotated: %+v", out.RecommendationItems)
	}
}

func TestScenarioDeclaresPostgresActivityOnlyForPostgresScenarios(t *testing.T) {
	if !scenarioDeclaresEvidenceType(rdsConnectionTestAlert(), "postgres_activity") {
		t.Fatal("rds connection usage scenario must declare postgres_activity")
	}
	if !scenarioDeclaresEvidenceType(longTransactionTestAlert(), "postgres_activity") {
		t.Fatal("pg long transaction scenario must keep declaring postgres_activity")
	}
	if scenarioDeclaresEvidenceType(evidenceTestAlert(), "postgres_activity") {
		t.Fatal("hostsat scenario must not trigger postgres collection")
	}
}

func TestSendMessageRDSConnectionCollectsEvidenceAndDiagnoses(t *testing.T) {
	svc, repo, _, _, _, _ := newChatTestService(t)
	svc.alerts = &fakeAnalyzeAlertReader{alert: rdsConnectionTestAlert()}
	svc.evidence = &fakeMetricCollectorByMetric{results: map[string]*MetricEvidenceResult{
		"rds083_conn_usage":           rdsMetricFixture("rds083_conn_usage", "%", 70, 92.5, 88),
		"rds001_cpu_util":             rdsMetricFixture("rds001_cpu_util", "%", 20, 30, 25),
		"rds002_mem_util":             rdsMetricFixture("rds002_mem_util", "%", 50, 55, 52),
		"disk_io_usage":               rdsMetricFixture("disk_io_usage", "%", 10, 18, 12),
		"rds042_database_connections": rdsMetricFixture("rds042_database_connections", "count", 90, 140, 132),
		"active_connections":          rdsMetricFixture("active_connections", "count", 10, 35, 22),
	}}
	postgresPort := &fakePostgresEvidencePort{result: &PostgresEvidenceResult{
		Status: EvidenceStatusOK,
		Sessions: []PostgresSession{
			{SessionID: 11, SampleTime: "2023-11-14T22:00:00Z", SessionStatus: "active", TransactionExecutionTime: 5},
			{SessionID: 12, SampleTime: "2023-11-14T22:00:00Z", SessionStatus: "idle", TransactionExecutionTime: 0},
		},
	}}
	svc.SetPostgresEvidence(postgresPort, &fakePostgresEvidenceStore{}, 0)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a-rds-conn"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析这条 RDS 连接使用率告警",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if postgresPort.calls != 1 {
		t.Fatalf("chat postgres collection calls = %d, want 1", postgresPort.calls)
	}
	if result.Answer.Diagnosis == nil || result.Answer.Diagnosis.RootCause.Code != "rds_connection_saturation" {
		t.Fatalf("chat diagnosis missing rdsconn classification: %+v", result.Answer.Diagnosis)
	}
	if result.Answer.Diagnosis.scenario != DiagnosisScenarioRDSConnection {
		t.Fatalf("chat diagnosis scenario = %q", result.Answer.Diagnosis.scenario)
	}
	if !hasToolCall(result.ToolCalls, chatToolPostgresActivity, EvidenceStatusOK) {
		t.Fatalf("postgres tool observation missing: %+v", result.ToolCalls)
	}
}
