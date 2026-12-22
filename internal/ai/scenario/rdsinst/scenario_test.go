package rdsinst

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func float64p(v float64) *float64 { return &v }

func TestMatchRDSInstanceAlerts(t *testing.T) {
	if score := New().Match(engine.DiagnosisSubject{MetricCode: "SYS.RDS/rds039_disk_util", ResourceType: "rds"}); score != matchBaseScore+10 {
		t.Fatalf("SYS.RDS must match with reduced score: %d", score)
	}
	if New().Match(engine.DiagnosisSubject{MetricCode: "SYS.ECS/cpu_util"}) != 0 {
		t.Fatal("non-RDS namespace must not match")
	}
	if score := New().Match(engine.DiagnosisSubject{MetricCode: "SYS.RDS/unknown_metric"}); score != matchBaseScore {
		t.Fatalf("unknown SYS.RDS metric must still match as fallback: %d", score)
	}
}

func TestEvidencePlanAndCompanions(t *testing.T) {
	plan := New().EvidencePlan(engine.DiagnosisSubject{})
	declared := map[string]bool{}
	for _, req := range plan {
		declared[req.Type] = true
	}
	for _, typ := range []string{"metrics", "postgres_activity", "postgres_db_log", "resource_saturation", "metric_periodicity", "recent_changes", "application_log", "trace", "rds_parameters", "application_metrics"} {
		if !declared[typ] {
			t.Fatalf("%s must be declared: %+v", typ, plan)
		}
	}
	companions := CompanionMetrics("rds039_disk_util")
	if len(companions) != len(companionOrder)-1 {
		t.Fatalf("companions mismatch: %+v", companions)
	}
	for _, spec := range companions {
		if spec.Metric == "rds039_disk_util" {
			t.Fatalf("alert metric must not be duplicated: %+v", companions)
		}
	}
}

func TestDeriveFactsAndClassifyEventsAndMetrics(t *testing.T) {
	threshold := 1.0
	restart := []engine.Evidence{{
		EvidenceID: "ev-rds-restart", Type: "metrics", Purpose: "alert_metric", Status: "ok",
		Payload: &evidence.MetricEvidenceResult{Status: evidence.EvidenceStatusOK, Metrics: []evidence.MetricEvidence{{
			Namespace: "SYS.RDS", Metric: "DatabaseProcessRestarted", Unit: "count",
			Threshold: &threshold, Operator: ">=",
		}}},
	}}
	facts := New().DeriveFacts(restart)
	if len(facts) != 1 || facts[0].Kind != "rds_event_observation" {
		t.Fatalf("event fact missing: %+v", facts)
	}
	if !strings.Contains(facts[0].Statement, "事件型") || !strings.Contains(facts[0].Statement, "不臆造") {
		t.Fatalf("event fact must disclose zero-sample semantics: %s", facts[0].Statement)
	}
	rc := New().Classify(facts, restart)
	if rc == nil || rc.Code != "rds_instance_restarted_event" || rc.Confidence != "high" {
		t.Fatalf("event classiflcation wrong: %+v", rc)
	}

	diskThreshold := 85.0
	disk := []engine.Evidence{{
		EvidenceID: "ev-rds-disk", Type: "metrics", Purpose: "alert_metric", Status: "ok",
		Payload: &evidence.MetricEvidenceResult{Status: evidence.EvidenceStatusOK, Metrics: []evidence.MetricEvidence{{
			Namespace: "SYS.RDS", Metric: "rds039_disk_util", Unit: "%",
			Threshold: &diskThreshold, Operator: ">", Peak: float64p(92), Last: float64p(90),
		}}},
	}}
	diskRC := New().Classify(New().DeriveFacts(disk), disk)
	if diskRC == nil || diskRC.Code != "rds_disk_saturation" {
		t.Fatalf("disk saturation classifier wrong: %+v", diskRC)
	}
	if !strings.Contains(diskRC.Summary, "仍需") {
		t.Fatalf("driver must stay undetermined: %s", diskRC.Summary)
	}
}

func TestMissingEvidenceAndRecommendations(t *testing.T) {
	full := MissingEvidence([]Evidence{
		{Type: "metrics", Purpose: "alert_metric", Status: "ok"},
		{Type: "postgres_activity", Status: "ok"},
		{Type: "postgres_lock", Status: "ok"},
		{Type: "postgres_wait_events", Status: "ok"},
		{Type: "postgres_top_sql", Status: "ok"},
		{Type: "postgres_db_log", Status: "ok"},
		{Type: "workload_resolution", Status: "ok"},
		{Type: "metrics", Purpose: "resource_saturation", Status: "ok"},
		{Type: "metrics", Purpose: "metric_periodicity", Status: "ok"},
		{Type: "recent_changes", Status: "ok"},
		{Type: "application_log", Status: "ok"},
		{Type: "trace", Status: "ok"},
		{Type: "k8s_workload_events", Status: "ok"},
		{Type: "rds_parameters", Status: "ok"},
		{Type: "application_metrics", Status: "ok"},
		{Type: "cmdb_topology", Status: "ok"},
	})
	if len(full) != 0 {
		t.Fatalf("full coverage mismatch: %v", full)
	}
	rc := &engine.RootCause{Code: "rds_disk_full_event"}
	items := New().Recommendations(nil, rc, nil)
	joined := ""
	for _, item := range items {
		joined += item.Text + "\n"
	}
	for _, want := range []string{"磁盘", "待人工确认", "不要直接重启"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("recommendation missing %q: %s", want, joined)
		}
	}
}
