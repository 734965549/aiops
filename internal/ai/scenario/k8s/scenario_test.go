package k8s

import (
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func floatPtr(v float64) *float64 { return &v }

func TestK8sMatchAndClassify(t *testing.T) {
	s := New()
	for _, subject := range []engine.DiagnosisSubject{
		{ResourceType: "pod"},
		{ResourceType: "host"},
		{MetricCode: "SYS.CCE/container_cpu_usage", Labels: map[string]string{"ces_namespace": "SYS.CCE"}},
	} {
		if score := s.Match(subject); score <= 0 {
			t.Fatalf("expected k8s match for %+v, got %d", subject, score)
		}
	}
	if score := s.Match(engine.DiagnosisSubject{ResourceType: "rds", Labels: map[string]string{"ces_namespace": "SYS.RDS"}}); score != 0 {
		t.Fatalf("rds alert must not match k8s scenario: %d", score)
	}
	ev := []engine.Evidence{{
		EvidenceID: "ev-k8s", Type: "metrics", Status: "ok", Purpose: "alert_metric",
		Payload: &evidence.MetricEvidenceResult{Status: evidence.EvidenceStatusOK, EvidenceID: "ev-k8s", Metrics: []evidence.MetricEvidence{{
			Metric: "container_memory_usage", Unit: "%", Threshold: floatPtr(85), Operator: ">",
			Peak: floatPtr(95), Points: [][2]float64{{1, 95}},
		}}},
	}}
	facts := s.DeriveFacts(ev)
	if len(facts) == 0 {
		t.Fatal("expected k8s facts")
	}
	root := s.Classify(facts, ev)
	if root == nil || root.Code != "k8s_workload_metric_breach" || root.Confidence != "high" {
		t.Fatalf("unexpected root cause: %+v", root)
	}
	if recs := s.Recommendations(facts, root, ev); len(recs) == 0 || recs[0].Source != "platform_rule" {
		t.Fatalf("recommendations missing: %+v", recs)
	}
}
