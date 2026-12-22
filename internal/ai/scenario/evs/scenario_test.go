package evs

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func float64p(v float64) *float64 { return &v }

func TestMatchEVSAlerts(t *testing.T) {
	if score := New().Match(engine.DiagnosisSubject{MetricCode: "SYS.EVS/deleteVolume"}); score != matchBaseScore {
		t.Fatalf("deleteVolume must match: %d", score)
	}
	if score := New().Match(engine.DiagnosisSubject{MetricCode: "SYS.EVS/extendVolume", ResourceType: "evs"}); score != matchBaseScore+10 {
		t.Fatalf("evs resource type must add confidence: %d", score)
	}
	if New().Match(engine.DiagnosisSubject{Labels: map[string]string{
		"ces_namespace": "SYS.EVS", "metric_name": "disk_device_write_await",
	}}) != matchBaseScore {
		t.Fatal("disk_device_write_await labels must match")
	}
	if New().Match(engine.DiagnosisSubject{MetricCode: "SYS.EVS/unknown_metric"}) != 0 {
		t.Fatal("unknown EVS metric must not match")
	}
	if New().Match(engine.DiagnosisSubject{MetricCode: "SYS.ECS/cpu_util"}) != 0 {
		t.Fatal("non-EVS namespace must not match")
	}
}

func TestEvidencePlanEVS(t *testing.T) {
	plan := New().EvidencePlan(engine.DiagnosisSubject{})
	required := map[string]bool{}
	declared := map[string]bool{}
	for _, req := range plan {
		declared[req.Type] = true
		required[req.Type] = req.Required
	}
	for _, typ := range []string{"metrics", "metric_periodicity", "recent_changes", "topology", "application_log"} {
		if !declared[typ] {
			t.Fatalf("%s must be declared in evidence plan: %+v", typ, plan)
		}
	}
	if !required["metrics"] {
		t.Fatalf("metrics must be required: %+v", plan)
	}
}

func eventMetricFixture(metric string) *evidence.MetricEvidenceResult {
	threshold := 1.0
	return &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-evs-event-1",
		Metrics: []evidence.MetricEvidence{{
			Namespace: "SYS.EVS", Metric: metric, Unit: "count",
			Threshold: &threshold, Operator: ">=",
		}},
	}
}

func TestDeriveFactsAndClassifyEventMetrics(t *testing.T) {
	items := []engine.Evidence{{
		EvidenceID: "ev-evs-event-1", Type: "metrics", Purpose: "alert_metric", Status: "ok",
		Payload: eventMetricFixture("deleteVolume"),
	}}
	facts := New().DeriveFacts(items)
	if len(facts) != 1 || facts[0].Kind != "evs_volume_event_observation" {
		t.Fatalf("event fact missing: %+v", facts)
	}
	if !strings.Contains(facts[0].Statement, "事件型") || !strings.Contains(facts[0].Statement, "不臆造") {
		t.Fatalf("event fact must disclose no-sample semantics: %s", facts[0].Statement)
	}
	rc := New().Classify(facts, items)
	if rc == nil || rc.Code != "evs_volume_delete_event" || rc.Confidence != "high" {
		t.Fatalf("deleteVolume must classify delete event: %+v", rc)
	}
	if !strings.Contains(rc.Summary, "事件型") || !strings.Contains(rc.Summary, "仍需") {
		t.Fatalf("classification must keep driver undetermined: %s", rc.Summary)
	}

	extendItems := []engine.Evidence{{
		EvidenceID: "ev-evs-extend-1", Type: "metrics", Purpose: "alert_metric", Status: "ok",
		Payload: eventMetricFixture("extendVolume"),
	}}
	extendRC := New().Classify(nil, extendItems)
	if extendRC == nil || extendRC.Code != "evs_volume_extend_event" {
		t.Fatalf("extendVolume must classify extend event: %+v", extendRC)
	}
}

func TestClassifyPerformanceMetricAndMissingEvidence(t *testing.T) {
	threshold := 100.0
	items := []engine.Evidence{{
		EvidenceID: "ev-evs-latency-1", Type: "metrics", Purpose: "alert_metric", Status: "ok",
		Payload: &evidence.MetricEvidenceResult{
			Status: evidence.EvidenceStatusOK,
			Metrics: []evidence.MetricEvidence{{
				Namespace: "SYS.EVS", Metric: "disk_device_write_await", Unit: "ms",
				Threshold: &threshold, Operator: ">", Peak: float64p(150), Last: float64p(120),
			}},
		},
	}}
	facts := New().DeriveFacts(items)
	if len(facts) == 0 || facts[0].Kind != "evs_alert_metric_breach" {
		t.Fatalf("performance breach fact missing: %+v", facts)
	}
	rc := New().Classify(facts, items)
	if rc == nil || rc.Code != "evs_disk_io_latency_high" || rc.Confidence != "high" {
		t.Fatalf("write await breach must classify latency: %+v", rc)
	}

	full := MissingEvidence([]Evidence{
		{Type: "metrics", Purpose: "alert_metric", Status: "ok"},
		{Type: "metrics", Purpose: "metric_periodicity", Status: "ok"},
		{Type: "recent_changes", Status: "ok"},
		{Type: "topology", Status: "ok"},
		{Type: "application_log", Status: "ok"},
		{Type: "cmdb_topology", Status: "ok"},
	})
	if len(full) != 0 {
		t.Fatalf("full evidence must have no missing: %v", full)
	}
	partial := MissingEvidence([]Evidence{{Type: "metrics", Purpose: "alert_metric", Status: "ok"}})
	want := map[string]bool{"metric_periodicity": true, "recent_changes": true, "topology": true, "application_log": true, "cmdb_topology": true}
	for _, item := range partial {
		delete(want, item)
	}
	if len(want) != 0 {
		t.Fatalf("missing evidence mismatch: %v", partial)
	}
}

func TestRecommendationsKeepDestructiveActionsBehindConfirmation(t *testing.T) {
	rc := &engine.RootCause{Code: "evs_volume_delete_event"}
	items := New().Recommendations(nil, rc, nil)
	joined := ""
	for _, item := range items {
		joined += item.Text + "\n"
	}
	for _, want := range []string{"变更或工单", "待人工确认", "不要直接删除"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("recommendation missing %q: %s", want, joined)
		}
	}
}
