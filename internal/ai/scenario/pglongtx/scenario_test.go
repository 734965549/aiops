package pglongtx

import (
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
)

func TestMatchRDSlongTransactionMetric(t *testing.T) {
	s := New()
	score := s.Match(engine.DiagnosisSubject{MetricCode: "SYS.RDS/oldest_transaction_duration"})
	if score < 80 {
		t.Fatalf("rds long transaction metric must score high: %d", score)
	}
}

func TestMatchLabelsFallback(t *testing.T) {
	s := New()
	score := s.Match(engine.DiagnosisSubject{
		Labels: map[string]string{"ces_namespace": "SYS.RDS", "metric_name": "oldest_transaction_duration"},
	})
	if score < 80 {
		t.Fatalf("label-based match must score high: %d", score)
	}
}

func TestMatchUnrelatedReturnsZero(t *testing.T) {
	s := New()
	if score := s.Match(engine.DiagnosisSubject{MetricCode: "SYS.ECS/cpu_util"}); score != 0 {
		t.Fatalf("unrelated subject must score zero: %d", score)
	}
}

func TestEvidencePlanRequiresPostgresActivity(t *testing.T) {
	plan := New().EvidencePlan(engine.DiagnosisSubject{})
	found := false
	for _, req := range plan {
		if req.Type == "postgres_activity" && req.Required {
			found = true
		}
	}
	if !found {
		t.Fatal("postgres_activity must be required in pglongtx plan")
	}
}

func TestEvidencePlanV2DeclaresRecentChangesAndGapTools(t *testing.T) {
	plan := New().EvidencePlan(engine.DiagnosisSubject{})
	byType := map[string]engine.EvidenceRequirement{}
	for _, req := range plan {
		byType[req.Type] = req
	}
	// D9 声明缺口关闭：recent_changes 采集本就计划驱动，pglongtx 不声明则 PG 诊断永远不采集。
	rc, ok := byType["recent_changes"]
	if !ok {
		t.Fatal("recent_changes must be declared in pglongtx plan v2")
	}
	if rc.Required {
		t.Fatal("recent_changes stays optional (P1-6 前为佐证级)")
	}
	if rc.GapTool != "changes.query" {
		t.Fatalf("recent_changes gap tool: %q", rc.GapTool)
	}
	// 缺口→工具映射（design §7.2）：应用原因链各项均有登记工具补查。
	wantTools := map[string]string{
		"postgres_activity":   "postgres.session.lifecycle",
		"postgres_lock":       "postgres.session.lifecycle",
		"postgres_db_log":     "postgres.db_log.query",
		"workload_resolution": "workload.resolve",
		"application_log":     "logs.query",
		"trace":               "trace.query",
		"metrics":             "metrics.query",
		"resource_saturation": "metrics.query",
		"rds_parameters":      "rds.parameters.query",
		"application_metrics":  "app.metrics.query",
	}
	for typ, want := range wantTools {
		req, ok := byType[typ]
		if !ok {
			t.Fatalf("plan missing type %s", typ)
		}
		if req.GapTool != want {
			t.Errorf("%s gap tool = %q, want %q", typ, req.GapTool, want)
		}
	}
}

func TestGapToolForCoverageItemResolvesAliases(t *testing.T) {
	cases := map[string]string{
		"postgres_activity":           "postgres.session.lifecycle",
		"postgres_lock":               "postgres.session.lifecycle",
		"postgres_db_logs":            "postgres.db_log.query",
		"session_end":                 "postgres.db_log.query",
		"client_workload_resolution":  "workload.resolve",
		"call_chain_trace":            "trace.query",
		"application_logs":            "logs.query",
		"ces_metric_points":           "metrics.query",
		"resource_saturation_metrics": "metrics.query",
		"recent_changes":              "changes.query",
		"rds_parameters":              "rds.parameters.query",
		"application_metrics":          "app.metrics.query",
	}
	for item, want := range cases {
		if got := GapToolForCoverageItem(item); got != want {
			t.Errorf("GapToolForCoverageItem(%q) = %q, want %q", item, got, want)
		}
	}
	if got := GapToolForCoverageItem("alert_rule_snapshot"); got != "" {
		t.Fatalf("unmapped item must resolve empty, got %q", got)
	}
}
