package application

import (
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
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
	// 进程级/变更源未接入——必须显式缺失而非沉默。
	if len(diagnosis.MissingEvidence) != 2 ||
		diagnosis.MissingEvidence[0] != "process_metrics" || diagnosis.MissingEvidence[1] != "recent_changes" {
		t.Fatalf("missing = %v, want [process_metrics recent_changes]", diagnosis.MissingEvidence)
	}
}

func TestFillHostsatShapingStateGuardsAndCoverage(t *testing.T) {
	// PG 场景不触发。
	pg := &ChatDiagnosis{scenario: DiagnosisScenarioPostgresLongTransaction}
	fillHostsatShapingState(pg, &chatContextData{})
	if len(pg.MissingEvidence) != 0 {
		t.Fatalf("pg diagnosis must not be touched: %v", pg.MissingEvidence)
	}
	// 全覆盖（含未来接入的进程级/变更源）时无缺失。
	full := &ChatDiagnosis{scenario: DiagnosisScenarioHostSaturation}
	fillHostsatShapingState(full, &chatContextData{EvidenceItems: []EvidenceEnvelope{
		{Type: "metrics", Purpose: "alert_metric", Status: "ok"},
		{Type: "metrics", Purpose: "resource_saturation", Status: "ok"},
		{Type: "process_metrics", Status: "ok"},
		{Type: "recent_changes", Status: "ok"},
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
	}})
	if len(full.MissingEvidence) != 0 {
		t.Fatalf("full rdsconn coverage must be empty, got %v", full.MissingEvidence)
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
