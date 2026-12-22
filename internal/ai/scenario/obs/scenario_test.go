package obs

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func float64p(v float64) *float64 { return &v }

func TestMatchOBSAlerts(t *testing.T) {
	if score := New().Match(engine.DiagnosisSubject{MetricCode: "SYS.OBS/setBucketPolicy", ResourceType: "obs"}); score != matchBaseScore+10 {
		t.Fatalf("setBucketPolicy must match: %d", score)
	}
	if New().Match(engine.DiagnosisSubject{MetricCode: "SYS.ECS/cpu_util"}) != 0 {
		t.Fatal("non-OBS namespace must not match")
	}
}

func TestFactsClassifyAndMissingEvidence(t *testing.T) {
	threshold := 1.0
	event := []engine.Evidence{{
		EvidenceID: "ev-obs-policy", Type: "metrics", Purpose: "alert_metric", Status: "ok",
		Payload: &evidence.MetricEvidenceResult{Status: evidence.EvidenceStatusOK, Metrics: []evidence.MetricEvidence{{
			Namespace: "SYS.OBS", Metric: "setBucketPolicy", Unit: "count",
			Threshold: &threshold, Operator: ">=",
		}}},
	}}
	facts := New().DeriveFacts(event)
	if len(facts) != 1 || facts[0].Kind != "obs_bucket_event_observation" {
		t.Fatalf("event fact missing: %+v", facts)
	}
	rc := New().Classify(facts, event)
	if rc == nil || rc.Code != "obs_bucket_policy_event" || rc.Confidence != "high" {
		t.Fatalf("event classification wrong: %+v", rc)
	}
	if !strings.Contains(rc.Summary, "仍需") {
		t.Fatalf("driver must stay undetermined: %s", rc.Summary)
	}

	latThreshold := 1000.0
	latency := []engine.Evidence{{
		EvidenceID: "ev-obs-latency", Type: "metrics", Purpose: "alert_metric", Status: "ok",
		Payload: &evidence.MetricEvidenceResult{Status: evidence.EvidenceStatusOK, Metrics: []evidence.MetricEvidence{{
			Namespace: "SYS.OBS", Metric: "request_put_size_le_1MB_latency", Unit: "ms",
			Threshold: &latThreshold, Operator: ">", Peak: float64p(1500), Last: float64p(1200),
		}}},
	}}
	latRC := New().Classify(nil, latency)
	if latRC == nil || latRC.Code != "obs_put_latency_high" {
		t.Fatalf("latency classification wrong: %+v", latRC)
	}

	partial := MissingEvidence([]Evidence{{Type: "metrics", Purpose: "alert_metric", Status: "ok"}})
	missing := map[string]bool{}
	for _, item := range partial {
		missing[item] = true
	}
	for _, want := range []string{"metric_periodicity", "recent_changes", "application_log"} {
		if !missing[want] {
			t.Fatalf("%s must be missing: %v", want, partial)
		}
	}
	joined := ""
	for _, item := range New().Recommendations(nil, rc, nil) {
		joined += item.Text + "\n"
	}
	for _, want := range []string{"桶策略", "待人工确认", "不要直接删除桶"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("recommendation missing %q: %s", want, joined)
		}
	}
}
