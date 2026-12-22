package ecsproc

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func float64p(v float64) *float64 { return &v }

func TestMatchECSProcessAlerts(t *testing.T) {
	if score := New().Match(engine.DiagnosisSubject{MetricCode: "AGT.ECS/proc_zombie_count", ResourceType: "ecs"}); score != matchBaseScore+10 {
		t.Fatalf("AGT.ECS proc_zombie_count must match: %d", score)
	}
	if score := New().Match(engine.DiagnosisSubject{Labels: map[string]string{"ces_namespace": "SYS.ECS", "metric_name": "proc_zombie_count"}}); score != matchBaseScore {
		t.Fatalf("label-based match failed: %d", score)
	}
	if New().Match(engine.DiagnosisSubject{MetricCode: "AGT.ECS/cpu_usage"}) != 0 {
		t.Fatal("other ECS metrics must not match ecsproc")
	}
}

func TestFactsClassifyAndMissingEvidence(t *testing.T) {
	threshold := 5.0
	items := []engine.Evidence{{
		EvidenceID: "ev-zombie-1", Type: "metrics", Purpose: "alert_metric", Status: "ok",
		Payload: &evidence.MetricEvidenceResult{Status: evidence.EvidenceStatusOK, Metrics: []evidence.MetricEvidence{{
			Namespace: "AGT.ECS", Metric: "proc_zombie_count", Unit: "count",
			Threshold: &threshold, Operator: ">", Peak: float64p(12), Last: float64p(10),
		}}},
	}}
	facts := New().DeriveFacts(items)
	if len(facts) == 0 || facts[0].Kind != "ecs_proc_zombie_breach" {
		t.Fatalf("breach fact missing: %+v", facts)
	}
	rc := New().Classify(facts, items)
	if rc == nil || rc.Code != "ecs_proc_zombie_high" || rc.Confidence != "high" {
		t.Fatalf("classify failed: %+v", rc)
	}
	if !strings.Contains(rc.Summary, "仍需") {
		t.Fatalf("driver must stay undetermined: %s", rc.Summary)
	}
	partial := MissingEvidence([]Evidence{{Type: "metrics", Purpose: "alert_metric", Status: "ok"}})
	missing := map[string]bool{}
	for _, item := range partial {
		missing[item] = true
	}
	for _, want := range []string{"resource_saturation", "process_metrics", "metric_periodicity", "recent_changes", "application_log", "trace"} {
		if !missing[want] {
			t.Fatalf("%s must be reported missing: %v", want, partial)
		}
	}
	companions := CompanionMetrics("proc_zombie_count")
	if len(companions) == 0 {
		t.Fatal("companions missing")
	}
	for _, spec := range companions {
		if spec.Namespace == "" || len(spec.DimensionKeys) != 1 || spec.DimensionKeys[0] != "instance_id" {
			t.Fatalf("companion spec malformed: %+v", spec)
		}
	}
}
