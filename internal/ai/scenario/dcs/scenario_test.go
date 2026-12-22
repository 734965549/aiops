package dcs

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func float64p(v float64) *float64 { return &v }

func TestMatchDCSAlerts(t *testing.T) {
	for _, metric := range []string{"memory_usage", "cpu_usage"} {
		if score := New().Match(engine.DiagnosisSubject{MetricCode: "SYS.DCS/" + metric}); score != matchBaseScore {
			t.Fatalf("%s must match: %d", metric, score)
		}
	}
	if score := New().Match(engine.DiagnosisSubject{MetricCode: "SYS.DCS/memory_usage", ResourceType: "dcs"}); score != matchBaseScore+10 {
		t.Fatalf("dcs resource type must add confidence: %d", score)
	}
	if New().Match(engine.DiagnosisSubject{MetricCode: "SYS.DCS/unknown"}) != 0 {
		t.Fatal("unknown DCS metric must not match")
	}
	if New().Match(engine.DiagnosisSubject{MetricCode: "SYS.DMS/group_msgs"}) != 0 {
		t.Fatal("non-DCS namespace must not match")
	}
}

func TestEvidencePlanAndCompanionMetrics(t *testing.T) {
	plan := New().EvidencePlan(engine.DiagnosisSubject{})
	declared := map[string]bool{}
	required := map[string]bool{}
	for _, req := range plan {
		declared[req.Type] = true
		required[req.Type] = req.Required
	}
	for _, typ := range []string{"metrics", "resource_saturation", "metric_periodicity", "recent_changes", "application_log", "trace"} {
		if !declared[typ] {
			t.Fatalf("%s must be declared in evidence plan: %+v", typ, plan)
		}
	}
	if !required["metrics"] {
		t.Fatalf("metrics must be required: %+v", plan)
	}
	companions := CompanionMetrics("memory_usage")
	if len(companions) != 1 || companions[0].Metric != "cpu_usage" {
		t.Fatalf("memory alert companions mismatch: %+v", companions)
	}
	if companions[0].Namespace != "SYS.DCS" || companions[0].Period != 300 {
		t.Fatalf("DCS companion namespace/period mismatch: %+v", companions[0])
	}
}

func TestDeriveFactsAndClassify(t *testing.T) {
	threshold := 70.0
	items := []engine.Evidence{{
		EvidenceID: "ev-dcs-mem-1", Type: "metrics", Purpose: "alert_metric", Status: "ok",
		Payload: &evidence.MetricEvidenceResult{
			Status: evidence.EvidenceStatusOK,
			Metrics: []evidence.MetricEvidence{{
				Namespace: "SYS.DCS", Metric: "memory_usage", Unit: "%",
				Threshold: &threshold, Operator: ">", Peak: float64p(85), Last: float64p(78),
			}},
		},
	}}
	facts := New().DeriveFacts(items)
	if len(facts) == 0 || facts[0].Kind != "dcs_alert_metric_breach" {
		t.Fatalf("DCS breach fact missing: %+v", facts)
	}
	rc := New().Classify(facts, items)
	if rc == nil || rc.Code != "dcs_memory_saturation" || rc.Confidence != "high" {
		t.Fatalf("memory breach must classify memory saturation: %+v", rc)
	}
	if !strings.Contains(rc.Summary, "仍需") {
		t.Fatalf("memory classification must keep driver undetermined: %s", rc.Summary)
	}

	cpuThreshold := 80.0
	cpu := []engine.Evidence{{
		EvidenceID: "ev-dcs-cpu-1", Type: "metrics", Purpose: "alert_metric", Status: "ok",
		Payload: &evidence.MetricEvidenceResult{
			Status: evidence.EvidenceStatusOK,
			Metrics: []evidence.MetricEvidence{{
				Namespace: "SYS.DCS", Metric: "cpu_usage", Unit: "%",
				Threshold: &cpuThreshold, Operator: ">", Peak: float64p(95), Last: float64p(88),
			}},
		},
	}}
	cpuRC := New().Classify(nil, cpu)
	if cpuRC == nil || cpuRC.Code != "dcs_cpu_saturation" {
		t.Fatalf("cpu breach must classify cpu saturation: %+v", cpuRC)
	}
}

func TestCompanionFactAndMissingEvidence(t *testing.T) {
	items := []engine.Evidence{{
		EvidenceID: "ev-dcs-companion-1", Type: "metrics", Purpose: "resource_saturation", Status: "ok",
		Payload: &evidence.MetricEvidenceResult{
			Status: evidence.EvidenceStatusOK,
			Metrics: []evidence.MetricEvidence{{
				Namespace: "SYS.DCS", Metric: "cpu_usage", Unit: "%",
				Peak: float64p(40), Last: float64p(35),
			}},
		},
	}}
	facts := New().DeriveFacts(items)
	if len(facts) != 1 || facts[0].Kind != "dcs_companion_metric" {
		t.Fatalf("companion fact missing: %+v", facts)
	}
	if !strings.Contains(facts[0].Statement, "CPU使用率") {
		t.Fatalf("companion label missing: %s", facts[0].Statement)
	}
	full := MissingEvidence([]Evidence{
		{Type: "metrics", Purpose: "alert_metric", Status: "ok"},
		{Type: "metrics", Purpose: "resource_saturation", Status: "ok"},
		{Type: "metrics", Purpose: "metric_periodicity", Status: "ok"},
		{Type: "recent_changes", Status: "ok"},
		{Type: "application_log", Status: "ok"},
		{Type: "trace", Status: "ok"},
		{Type: "cmdb_topology", Status: "ok"},
	})
	if len(full) != 0 {
		t.Fatalf("full evidence must have no missing: %v", full)
	}
	partial := MissingEvidence([]Evidence{{Type: "metrics", Purpose: "alert_metric", Status: "ok"}})
	want := map[string]bool{"resource_saturation": true, "metric_periodicity": true, "recent_changes": true, "application_log": true, "trace": true, "cmdb_topology": true}
	for _, item := range partial {
		delete(want, item)
	}
	if len(want) != 0 {
		t.Fatalf("missing evidence mismatch: %v", partial)
	}
}
