package rdsconn

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func float64p(v float64) *float64 { return &v }

func connectionMetricFixture() *evidence.MetricEvidenceResult {
	return &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-conn-1",
		Metrics: []evidence.MetricEvidence{{
			Namespace: "SYS.RDS", Metric: connectionUsageMetric, Unit: "Percent",
			Threshold: float64p(80), Operator: ">", Peak: float64p(92.5), Last: float64p(88),
			PeakAtLocal:  "2026-12-14 10:20:00",
			BreachPoints: 9, BreachDurationSeconds: 2700, LongestBreachSeconds: 2700,
			BreachEpisodes: 1, BreachDays: 1,
		}},
	}
}

func TestMatchRDSConnectionUsageAlert(t *testing.T) {
	if score := New().Match(engine.DiagnosisSubject{MetricCode: "SYS.RDS/rds083_conn_usage"}); score != matchScore {
		t.Fatalf("canonical conn usage alert must match: %d", score)
	}
	if score := New().Match(engine.DiagnosisSubject{
		MetricCode: "SYS.RDS/rds083_conn_usage", ResourceType: "rds",
	}); score != matchScore+10 {
		t.Fatalf("rds resource type must add confidence: %d", score)
	}
	if New().Match(engine.DiagnosisSubject{Labels: map[string]string{
		"ces_namespace": "SYS.RDS", "metric_name": "conn_usage",
	}}) != matchScore {
		t.Fatal("conn_usage alias must match")
	}
	if New().Match(engine.DiagnosisSubject{MetricCode: "SYS.RDS/oldest_transaction_duration"}) != 0 {
		t.Fatal("long transaction metric must not match rdsconn")
	}
	if New().Match(engine.DiagnosisSubject{MetricCode: "SYS.RDS/rds042_database_connections"}) != 0 {
		t.Fatal("raw connection count metric is companion evidence, not the usage scenario trigger")
	}
}

func TestEvidencePlanAndCompanionMetrics(t *testing.T) {
	plan := New().EvidencePlan(engine.DiagnosisSubject{})
	required := map[string]bool{}
	declared := map[string]engine.EvidenceRequirement{}
	for _, req := range plan {
		declared[req.Type] = req
		required[req.Type] = req.Required
	}
	for _, evidenceType := range []string{"metrics", "postgres_activity"} {
		if !required[evidenceType] {
			t.Fatalf("%s must be required in evidence plan: %+v", evidenceType, plan)
		}
	}
	for _, evidenceType := range []string{"resource_saturation", "rds_parameters", "application_metrics", "metric_periodicity", "workload_resolution"} {
		if _, ok := declared[evidenceType]; !ok {
			t.Fatalf("%s must be declared in evidence plan: %+v", evidenceType, plan)
		}
	}
	companions := CompanionMetrics()
	joined := ""
	for _, spec := range companions {
		joined += spec.Aspect + "=" + spec.Metric + "\n"
	}
	for _, want := range []string{"cpu=rds001_cpu_util", "memory=rds002_mem_util", "io=disk_io_usage", "connection_count=rds042_database_connections", "active_connections=active_connections"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("companion %s missing: %s", want, joined)
		}
	}
}

func TestDeriveFactsConnectionBreachPatternAndCompanions(t *testing.T) {
	companion := &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK,
		Metrics: []evidence.MetricEvidence{
			{Metric: connectionCountMetric, Unit: "Count", First: float64p(90), Peak: float64p(140), Last: float64p(132), EvidenceID: "ev-count"},
			{Metric: activeConnectionsMetric, Unit: "Count", First: float64p(10), Peak: float64p(35), Last: float64p(22), EvidenceID: "ev-active"},
		},
	}
	items := []engine.Evidence{
		{EvidenceID: "ev-conn-1", Type: "metrics", Status: "ok", Payload: connectionMetricFixture()},
		{EvidenceID: "ev-count", Type: "metrics", Status: "ok", Payload: companion},
		{EvidenceID: "ev-active", Type: "metrics", Status: "ok", Payload: companion},
	}
	facts := New().DeriveFacts(items)
	kinds := map[string]int{}
	for _, fact := range facts {
		kinds[fact.Kind]++
	}
	if kinds["connection_saturation_breach"] != 1 || kinds["connection_usage_pattern"] != 1 {
		t.Fatalf("connection facts missing or duplicated: %+v", facts)
	}
	if kinds["resource_context"] != 2 {
		t.Fatalf("shared companion aggregate must be deduplicated by series evidence id: %+v", facts)
	}
	var breach *engine.Fact
	for i := range facts {
		if facts[i].Kind == "connection_saturation_breach" {
			breach = &facts[i]
		}
	}
	if breach == nil || !strings.Contains(breach.Statement, "92.5%") || !strings.Contains(breach.Statement, "80%") {
		t.Fatalf("breach fact must carry measured magnitudes: %+v", breach)
	}
	if breach.Pointer != "/metrics/0" {
		t.Fatalf("single metric snapshot must point at /metrics/0: %+v", breach)
	}
}

func TestDeriveFactsPeriodicityIsNotRestatedAsAlertWindowBreach(t *testing.T) {
	periodicity := connectionMetricFixture()
	periodicity.WindowStart = 1000000
	periodicity.WindowEnd = periodicity.WindowStart + 14*24*3600
	facts := New().DeriveFacts([]engine.Evidence{{
		EvidenceID: "ev-period", Type: "metrics", Purpose: "metric_periodicity", Status: "ok", Payload: periodicity,
	}})
	kinds := map[string]int{}
	joined := ""
	for _, fact := range facts {
		kinds[fact.Kind]++
		joined += fact.Statement + "\n"
	}
	if kinds["connection_saturation_breach"] != 0 || kinds["connection_usage_pattern"] != 0 {
		t.Fatalf("periodicity must not be restated as alert-window breach facts: %+v", facts)
	}
	if kinds["metric_periodicity_profile"] != 1 || !strings.Contains(joined, "14 天逐小时画像") {
		t.Fatalf("periodicity must produce explicit long-window profile fact: %+v", facts)
	}
}

func TestDeriveFactsSessionDistributionAndIdleInTransaction(t *testing.T) {
	activity := &evidence.PostgresEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-pg-1",
		Sessions: []evidence.PostgresSession{
			{SessionID: 11, SampleTime: "2026-12-14T10:00:00Z", SessionStatus: "active", TransactionExecutionTime: 5},
			{SessionID: 11, SampleTime: "2026-12-14T10:05:00Z", SessionStatus: "idle", TransactionExecutionTime: 0},
			{SessionID: 12, SampleTime: "2026-12-14T10:05:00Z", SessionStatus: "idle in transaction", TransactionExecutionTime: 300},
			{SessionID: 13, SampleTime: "2026-12-14T10:05:00Z", SessionStatus: "active", TransactionExecutionTime: 20},
		},
	}
	facts := New().DeriveFacts([]engine.Evidence{{EvidenceID: "ev-pg-1", Type: "postgres_activity", Status: "ok", Payload: activity}})
	var distribution, idle *engine.Fact
	for i := range facts {
		switch facts[i].Kind {
		case "session_status_distribution":
			distribution = &facts[i]
		case "idle_in_transaction_connection":
			idle = &facts[i]
		}
	}
	if distribution == nil || !strings.Contains(distribution.Statement, "active=1") || !strings.Contains(distribution.Statement, "idle=1") || !strings.Contains(distribution.Statement, "idle in transaction=1") {
		t.Fatalf("latest per-pid distribution wrong: %+v", facts)
	}
	if idle == nil || !strings.Contains(idle.Statement, "最大已观测事务时长 300 秒") {
		t.Fatalf("idle-in-transaction connection fact missing: %+v", facts)
	}
	if strings.Contains(idle.Statement, "连接泄漏") {
		t.Fatalf("fact must not claim a leak: %s", idle.Statement)
	}
}

func TestDeriveFactsRDSMaxConnections(t *testing.T) {
	parameters := &evidence.RDSParametersEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-params-1",
		Parameters: []evidence.RDSParameterValue{{Name: "max_connections", Value: "500"}},
	}
	facts := New().DeriveFacts([]engine.Evidence{{EvidenceID: "ev-params-1", Type: "rds_parameters", Status: "ok", Payload: parameters}})
	if len(facts) != 1 || !strings.Contains(facts[0].Statement, "max_connections 当前生效值为 500") {
		t.Fatalf("max_connections fact missing: %+v", facts)
	}
	if facts[0].Pointer != "/parameters/0" {
		t.Fatalf("parameter pointer wrong: %+v", facts[0])
	}
}

func TestClassifyConnectionSaturationKeepsDriverUndetermined(t *testing.T) {
	rc := New().Classify(nil, []engine.Evidence{{
		EvidenceID: "ev-conn-1", Type: "metrics", Status: "ok", Payload: connectionMetricFixture(),
	}})
	if rc == nil || rc.Code != "rds_connection_saturation" || rc.Confidence != "high" {
		t.Fatalf("connection saturation must classify confirmed: %+v", rc)
	}
	for _, want := range []string{"连接使用率升高是状态", "驱动因", "仍需"} {
		if !strings.Contains(rc.Summary, want) {
			t.Fatalf("summary must keep driver undetermined (%q missing): %s", want, rc.Summary)
		}
	}
	if strings.Contains(rc.Summary, "连接泄漏") && !strings.Contains(rc.Summary, "连接泄漏、流量增长") {
		t.Fatalf("must not assert a leak: %s", rc.Summary)
	}
}

func TestClassifyNilWithoutBreach(t *testing.T) {
	fixture := connectionMetricFixture()
	fixture.Metrics[0].Peak = float64p(50)
	fixture.Metrics[0].BreachPoints = 0
	fixture.Metrics[0].BreachDurationSeconds = 0
	if rc := New().Classify(nil, []engine.Evidence{{
		EvidenceID: "ev-conn-1", Type: "metrics", Status: "ok", Payload: fixture,
	}}); rc != nil {
		t.Fatalf("no breach must not classify: %+v", rc)
	}
}

func TestClassifyRejectsNonHighWatermarkRuleDirection(t *testing.T) {
	for _, operator := range []string{"<", "<=", "=", "!=", "", "gt", "ge"} {
		fixture := connectionMetricFixture()
		fixture.Metrics[0].Operator = operator
		if rc := New().Classify(nil, []engine.Evidence{{
			EvidenceID: "ev-conn-1", Type: "metrics", Status: "ok", Payload: fixture,
		}}); rc != nil {
			t.Fatalf("operator %q must not classify connection saturation: %+v", operator, rc)
		}
	}
}

func TestDeriveFactsRejectsNonHighWatermarkPattern(t *testing.T) {
	for _, operator := range []string{"<", "<=", "=", "!=", "", "gt", "ge"} {
		fixture := connectionMetricFixture()
		fixture.Metrics[0].Operator = operator
		facts := New().DeriveFacts([]engine.Evidence{{
			EvidenceID: "ev-conn-1", Type: "metrics", Status: "ok", Payload: fixture,
		}})
		observation := false
		for _, fact := range facts {
			if fact.Kind == "connection_saturation_breach" || fact.Kind == "connection_usage_pattern" {
				t.Fatalf("operator %q must not produce saturation fact %s: %+v", operator, fact.Kind, facts)
			}
			if fact.Kind == "connection_metric_observation" {
				observation = true
				if !strings.Contains(fact.Statement, "未确认窗口内发生高水位连接饱和") {
					t.Fatalf("operator %q observation wording must stay directionally precise: %q", operator, fact.Statement)
				}
			}
		}
		if !observation {
			t.Fatalf("operator %q must retain neutral metric observation: %+v", operator, facts)
		}
	}
}

func TestClassifyUsesBreachedSeriesWhenSameMetricHasMultipleDimensions(t *testing.T) {
	fixture := connectionMetricFixture()
	first := fixture.Metrics[0]
	first.Peak = float64p(50)
	first.Labels = map[string]string{"rds_cluster_id": "inst-a"}
	second := first
	second.Peak = float64p(92.5)
	second.Labels = map[string]string{"rds_cluster_id": "inst-b"}
	fixture.Metrics = []evidence.MetricEvidence{first, second}
	rc := New().Classify(nil, []engine.Evidence{{
		EvidenceID: "ev-conn-1", Type: "metrics", Status: "ok", Payload: fixture,
	}})
	if rc == nil {
		t.Fatal("a breached same-metric series must classify even when another dimension did not breach")
	}
}

func TestClassifyEqualPeakRequiresGreaterOrEqualRule(t *testing.T) {
	fixture := connectionMetricFixture()
	fixture.Metrics[0].Peak = float64p(80)
	fixture.Metrics[0].Operator = ">"
	if rc := New().Classify(nil, []engine.Evidence{{
		EvidenceID: "ev-conn-1", Type: "metrics", Status: "ok", Payload: fixture,
	}}); rc != nil {
		t.Fatalf("strict > rule must not classify equal peak: %+v", rc)
	}
	fixture.Metrics[0].Operator = ">="
	rc := New().Classify(nil, []engine.Evidence{{
		EvidenceID: "ev-conn-1", Type: "metrics", Status: "ok", Payload: fixture,
	}})
	if rc == nil {
		t.Fatal(">= rule must classify equal peak")
	}
	if !strings.Contains(rc.Summary, "达到或超过阈值") {
		t.Fatalf(">= summary must not claim strict exceed: %s", rc.Summary)
	}
}

func TestClassifyIgnoresCompanionAndPeriodicityConnectionSeries(t *testing.T) {
	for _, purpose := range []string{"resource_saturation", "metric_periodicity", "process_metrics"} {
		fixture := connectionMetricFixture()
		if rc := New().Classify(nil, []engine.Evidence{{
			EvidenceID: "ev-companion", Type: "metrics", Status: "ok", Purpose: purpose, Payload: fixture,
		}}); rc != nil {
			t.Fatalf("%s evidence must not classify connection saturation: %+v", purpose, rc)
		}
	}
}

func TestMissingEvidenceUsesPurposeForMetricTypes(t *testing.T) {
	missing := MissingEvidence([]Evidence{
		{Type: "metrics", Purpose: "alert_metric", Status: "ok"},
		{Type: "metrics", Purpose: "resource_saturation", Status: "ok"},
		{Type: "metrics", Purpose: "metric_periodicity", Status: "ok"},
		{Type: "postgres_activity", Status: "ok"},
	})
	for _, present := range []string{"metrics", "resource_saturation", "metric_periodicity", "postgres_activity"} {
		for _, item := range missing {
			if item == present {
				t.Fatalf("%s must be satisfied: %+v", present, missing)
			}
		}
	}
	foundParameters := false
	for _, item := range missing {
		if item == "rds_parameters" {
			foundParameters = true
		}
	}
	if !foundParameters {
		t.Fatalf("rds_parameters must remain explicit missing evidence: %+v", missing)
	}
}

func TestRecommendationsSafetyWording(t *testing.T) {
	items := New().Recommendations([]engine.Fact{{Statement: "连接使用率越限模式为持续型：累计越限 2700 秒"}}, &engine.RootCause{Code: "rds_connection_saturation"}, nil)
	joined := ""
	for _, item := range items {
		joined += item.Text + "\n"
	}
	for _, want := range []string{"max_connections", "连接池", "待人工确认", "application_name 只是客户端自报线索"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("recommendations missing %q: %s", want, joined)
		}
	}
	if strings.Contains(joined, "直接终止会话或重启数据库；确需") == false {
		t.Fatalf("must explicitly forbid direct session kill/restart: %s", joined)
	}
}

func TestPromptAppendixSafetyWording(t *testing.T) {
	appendix := New().PromptAppendix()
	for _, want := range []string{"连接使用率升高是状态不是根因", "不得建议直接终止会话或重启数据库", "待人工确认"} {
		if !strings.Contains(appendix, want) {
			t.Fatalf("appendix missing %q: %s", want, appendix)
		}
	}
}
