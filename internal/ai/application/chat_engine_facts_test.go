package application

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/scenario/hostsat"
)

// v2 诊断装配行为 oracle：场景事实与分类必须保真落入诊断附件，
// PG 场景签名必须回填以启用既有场景专属兜底装配。
func TestDiagnosisFromEngineOutputPostgresScenario(t *testing.T) {
	facts := []engine.Fact{{
		Kind: "postgres_session", Statement: "会话 10231 状态 idle in transaction",
		EvidenceIDs: []string{"ev-pg-1"}, Pointer: "/sessions/0",
	}}
	rc := &engine.RootCause{
		Code: "idle_in_transaction", Confidence: "high",
		Summary: "已确认 2/2 条保留会话为空闲长事务", EvidenceIDs: []string{"ev-pg-1"},
	}
	diagnosis := diagnosisFromEngineOutput(facts, rc)
	if diagnosis.scenario != DiagnosisScenarioPostgresLongTransaction {
		t.Fatalf("postgres scenario marker must be set, got %q", diagnosis.scenario)
	}
	if diagnosis.RootCause.Status != "confirmed" || diagnosis.RootCause.Code != "idle_in_transaction" {
		t.Fatalf("high confidence must map confirmed: %+v", diagnosis.RootCause)
	}
	if len(diagnosis.Facts) != 1 || diagnosis.Facts[0].Pointer != "/sessions/0" {
		t.Fatalf("fact anchoring lost: %+v", diagnosis.Facts)
	}
	if diagnosis.Facts[0].EvidenceID != "ev-pg-1" {
		t.Fatalf("evidence id lost: %+v", diagnosis.Facts[0])
	}
}

func TestDiagnosisFromEngineOutputUndetermined(t *testing.T) {
	diagnosis := diagnosisFromEngineOutput(nil, nil)
	if diagnosis.RootCause.Status != "undetermined" {
		t.Fatalf("empty output must stay undetermined: %+v", diagnosis.RootCause)
	}
	if diagnosis.RootCause.Statement == "" {
		t.Fatal("undetermined root cause must explain that platform rules did not confirm a cause")
	}
	if diagnosis.scenario != "" {
		t.Fatalf("no scenario marker without signature: %q", diagnosis.scenario)
	}
	// medium confidence 映射 suspected。
	medium := diagnosisFromEngineOutput(nil, &engine.RootCause{Code: "lock_wait", Confidence: "medium"})
	if medium.RootCause.Status != "suspected" {
		t.Fatalf("medium must map suspected: %+v", medium.RootCause)
	}
}

// hostsat 场景回填与缺失证据链 oracle（3.7a）：cpu/memory/disk_saturation
// 分类码必须回填场景标记；缺失证据由场景包导出函数经信封投影推导。
func TestDiagnosisFromEngineOutputHostsatScenario(t *testing.T) {
	for _, code := range []string{"cpu_saturation", "memory_saturation", "disk_saturation"} {
		rc := &engine.RootCause{Code: code, Confidence: "high", Summary: "已确认 cpu 持续型饱和"}
		diagnosis := diagnosisFromEngineOutput(nil, rc)
		if diagnosis.scenario != DiagnosisScenarioHostSaturation {
			t.Fatalf("%s must backfill hostsat scenario, got %q", code, diagnosis.scenario)
		}
	}
	// 非饱和根因不误标。
	other := diagnosisFromEngineOutput(nil, &engine.RootCause{Code: "undetermined"})
	if other.scenario == DiagnosisScenarioHostSaturation {
		t.Fatal("undetermined must not be marked hostsat")
	}
}

func TestFillHostsatShapingStateMissingEvidence(t *testing.T) {
	diagnosis := &ChatDiagnosis{scenario: DiagnosisScenarioHostSaturation}
	data := &chatContextData{EvidenceItems: []EvidenceEnvelope{
		{EvidenceID: "ev-1", Type: "metrics", Purpose: "alert_metric", Status: "ok"},
		{EvidenceID: "ev-2", Type: "metrics", Purpose: "resource_saturation", Status: "ok"},
	}}
	fillHostsatShapingState(diagnosis, data)
	// 进程级/周期画像/变更源/CMDB 拓扑未接入——必须显式缺失而非沉默。
	if len(diagnosis.MissingEvidence) != 4 ||
		diagnosis.MissingEvidence[0] != "process_metrics" || diagnosis.MissingEvidence[1] != "metric_periodicity" ||
		diagnosis.MissingEvidence[2] != "recent_changes" || diagnosis.MissingEvidence[3] != "cmdb_topology" {
		t.Fatalf("missing = %v, want [process_metrics metric_periodicity recent_changes cmdb_topology]", diagnosis.MissingEvidence)
	}
}

func TestFillHostsatShapingStateGuardsAndCoverage(t *testing.T) {
	// PG 场景不触发。
	pg := &ChatDiagnosis{scenario: DiagnosisScenarioPostgresLongTransaction}
	fillHostsatShapingState(pg, &chatContextData{})
	if len(pg.MissingEvidence) != 0 {
		t.Fatalf("pg diagnosis must not be touched: %v", pg.MissingEvidence)
	}
	// 全覆盖（含进程级/周期画像/变更源）时无缺失。
	full := &ChatDiagnosis{scenario: DiagnosisScenarioHostSaturation}
	fillHostsatShapingState(full, &chatContextData{EvidenceItems: []EvidenceEnvelope{
		{Type: "metrics", Purpose: "alert_metric", Status: "ok"},
		{Type: "metrics", Purpose: "resource_saturation", Status: "ok"},
		{Type: "metrics", Purpose: "process_metrics", Status: "ok"},
		{Type: "metrics", Purpose: "metric_periodicity", Status: "ok"},
		{Type: "recent_changes", Status: "ok"},
		{Type: "cmdb_topology", Status: "ok"},
	}})
	if len(full.MissingEvidence) != 0 {
		t.Fatalf("full coverage must be empty, got %v", full.MissingEvidence)
	}
}

func TestDiagnosisFromEngineOutputRDSConnectionScenario(t *testing.T) {
	facts := []engine.Fact{{
		Kind: "connection_saturation_breach", Statement: "指标 rds083_conn_usage 峰值 92.5% 超过阈值 80%",
		EvidenceIDs: []string{"ev-metric-1"}, Pointer: "/metrics/0",
	}}
	rc := &engine.RootCause{
		Code: "rds_connection_saturation", Confidence: "high",
		Summary: "连接使用率指标已确认越限", EvidenceIDs: []string{"ev-metric-1"},
	}
	diagnosis := diagnosisFromEngineOutput(facts, rc)
	if diagnosis.scenario != DiagnosisScenarioRDSConnection {
		t.Fatalf("rdsconn scenario marker must be set, got %q", diagnosis.scenario)
	}
	if diagnosis.RootCause.Status != "confirmed" || diagnosis.Facts[0].Pointer != "/metrics/0" {
		t.Fatalf("rdsconn diagnosis conversion broken: %+v", diagnosis)
	}
	companionOnly := diagnosisFromEngineOutput([]engine.Fact{{Kind: "resource_context", Statement: "伴随指标"}}, nil)
	if companionOnly.scenario == DiagnosisScenarioRDSConnection {
		t.Fatal("companion-only facts must not mark rdsconn scenario")
	}
}

func TestFillRDSConnShapingStateMissingEvidence(t *testing.T) {
	diagnosis := &ChatDiagnosis{scenario: DiagnosisScenarioRDSConnection}
	fillRDSConnShapingState(diagnosis, &chatContextData{EvidenceItems: []EvidenceEnvelope{
		{Type: "metrics", Purpose: "alert_metric", Status: "ok"},
		{Type: "postgres_activity", Status: "ok"},
		{Type: "metrics", Purpose: "resource_saturation", Status: "ok"},
		{Type: "metrics", Purpose: "metric_periodicity", Status: "ok"},
	}})
	missing := map[string]bool{}
	for _, item := range diagnosis.MissingEvidence {
		missing[item] = true
	}
	for _, absent := range []string{"metrics", "postgres_activity", "resource_saturation", "metric_periodicity"} {
		if missing[absent] {
			t.Fatalf("%s must be satisfied: %+v", absent, diagnosis.MissingEvidence)
		}
	}
	for _, required := range []string{"rds_parameters", "application_metrics", "application_log", "trace", "recent_changes", "workload_resolution", "k8s_workload_events"} {
		if !missing[required] {
			t.Fatalf("%s must remain explicit missing evidence: %+v", required, diagnosis.MissingEvidence)
		}
	}

	full := &ChatDiagnosis{scenario: DiagnosisScenarioRDSConnection}
	fillRDSConnShapingState(full, &chatContextData{EvidenceItems: []EvidenceEnvelope{
		{Type: "metrics", Purpose: "alert_metric", Status: "ok"},
		{Type: "postgres_activity", Status: "ok"},
		{Type: "postgres_lock", Status: "ok"},
		{Type: "postgres_wait_events", Status: "ok"},
		{Type: "postgres_top_sql", Status: "ok"},
		{Type: "postgres_db_log", Status: "ok"},
		{Type: "workload_resolution", Status: "ok"},
		{Type: "application_log", Status: "ok"},
		{Type: "trace", Status: "ok"},
		{Type: "metrics", Purpose: "resource_saturation", Status: "ok"},
		{Type: "recent_changes", Status: "ok"},
		{Type: "k8s_workload_events", Status: "ok"},
		{Type: "rds_parameters", Status: "ok"},
		{Type: "application_metrics", Status: "ok"},
		{Type: "metrics", Purpose: "metric_periodicity", Status: "ok"},
		{Type: "cmdb_topology", Status: "ok"},
	}})
	if len(full.MissingEvidence) != 0 {
		t.Fatalf("full rdsconn coverage must be empty, got %v", full.MissingEvidence)
	}
}

func TestMetricSeriesEnvelopesGroupMultiSeriesSnapshot(t *testing.T) {
	peakRoot, peakData := 91.0, 87.0
	threshold := 80.0
	aggregate := &MetricEvidenceResult{
		Status: EvidenceStatusOK,
		Metrics: []MetricEvidence{
			{Metric: "disk_usedPercent", Unit: "%", Threshold: &threshold, Operator: ">", Peak: &peakRoot, EvidenceID: "ev-disk-query", Labels: map[string]string{"mount_point": "/"}, Points: [][2]float64{{1, 91}}},
			{Metric: "disk_usedPercent", Unit: "%", Threshold: &threshold, Operator: ">", Peak: &peakData, EvidenceID: "ev-disk-query", Labels: map[string]string{"mount_point": "/data"}, Points: [][2]float64{{1, 87}}},
		},
	}
	envelopes := envelopesFromMetricEvidence(aggregate, EvidencePurposeAlertMetric)
	if len(envelopes) != 1 {
		t.Fatalf("multi-series snapshot must produce one grouped envelope, got %+v", envelopes)
	}
	payload, ok := envelopes[0].Payload.(*MetricEvidenceResult)
	if !ok || len(payload.Metrics) != 2 {
		t.Fatalf("grouped envelope must retain all series in original order: %+v", envelopes[0].Payload)
	}
	data := &chatContextData{}
	appendEvidenceEnvelope(data, envelopes[0])
	facts := hostsat.New().DeriveFacts(engineEvidenceFromContext(data))
	pointers := map[string]bool{}
	breaches := 0
	for _, fact := range facts {
		if fact.Kind != "saturation_breach" {
			continue
		}
		breaches++
		pointers[fact.Pointer] = true
	}
	if breaches != 2 || !pointers["/metrics/0"] || !pointers["/metrics/1"] {
		t.Fatalf("multi-series facts must keep real snapshot series pointers: %+v", facts)
	}
}

func TestDiagnosisFromEngineOutputExplicitScenarioWinsOverSharedPostgresEvidence(t *testing.T) {
	facts := []engine.Fact{{Kind: "postgres_lock", Statement: "锁阻塞关系", EvidenceIDs: []string{"ev-lock-1"}}}
	rc := &engine.RootCause{Code: "rds_connection_saturation", Confidence: "high"}
	diagnosis := diagnosisFromEngineOutput(facts, rc, "rdsconn")
	if diagnosis.scenario != DiagnosisScenarioRDSConnection {
		t.Fatalf("explicit rdsconn scenario must win over shared postgres_lock fact, got %q", diagnosis.scenario)
	}
}

func TestMetricSeriesEnvelopesScopeAggregatePayload(t *testing.T) {
	peak := 42.0
	aggregate := &MetricEvidenceResult{
		Status: EvidenceStatusOK,
		Metrics: []MetricEvidence{
			{Metric: "cpu_util", EvidenceID: "ev-cpu", Peak: &peak, Points: [][2]float64{{1, 42}}},
			{Metric: "mem_usedPercent", EvidenceID: "ev-mem", Peak: &peak, Points: [][2]float64{{1, 42}}},
		},
	}
	envelopes := envelopesFromMetricEvidence(aggregate, EvidencePurposeResourceSaturation)
	if len(envelopes) != 2 {
		t.Fatalf("aggregate without synthetic evidence id must produce one envelope per series: %+v", envelopes)
	}
	data := &chatContextData{}
	for _, env := range envelopes {
		payload, ok := env.Payload.(*MetricEvidenceResult)
		if !ok || len(payload.Metrics) != 1 || payload.Metrics[0].EvidenceID != env.EvidenceID {
			t.Fatalf("series envelope payload must be scoped to its own snapshot: %+v", env)
		}
		appendEvidenceEnvelope(data, env)
	}
	facts := hostsat.New().DeriveFacts(engineEvidenceFromContext(data))
	if len(facts) != 2 {
		t.Fatalf("shared aggregate payload must not duplicate companion facts: %+v", facts)
	}
	for metric, evidenceID := range map[string]string{"cpu_util": "ev-cpu", "mem_usedPercent": "ev-mem"} {
		matched := false
		for _, fact := range facts {
			if strings.Contains(fact.Statement, metric) {
				matched = len(fact.EvidenceIDs) == 1 && fact.EvidenceIDs[0] == evidenceID && fact.Pointer == "/metrics/0"
			}
		}
		if !matched {
			t.Fatalf("companion fact for %s missing or mis-anchored: %+v", metric, facts)
		}
	}
}
