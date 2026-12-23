package storage

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func floatPtr(v float64) *float64 { return &v }

func TestStorageMatchAndClassify(t *testing.T) {
	s := New()
	subject := engine.DiagnosisSubject{
		ResourceType: "sfs", MetricCode: "SYS.SFS/write_bytes_intranet",
		Labels: map[string]string{"ces_namespace": "SYS.SFS", "metric_name": "write_bytes_intranet"},
	}
	if score := s.Match(subject); score <= 0 {
		t.Fatalf("expected storage match, got %d", score)
	}
	if score := s.Match(engine.DiagnosisSubject{ResourceType: "vpc", Labels: map[string]string{"ces_namespace": "SYS.VPC"}}); score != 0 {
		t.Fatalf("vpc alert must not match storage scenario: %d", score)
	}
	ev := []engine.Evidence{{
		EvidenceID: "ev-st", Type: "metrics", Status: "ok", Purpose: "alert_metric",
		Payload: &evidence.MetricEvidenceResult{Status: evidence.EvidenceStatusOK, EvidenceID: "ev-st", Metrics: []evidence.MetricEvidence{{
			Metric: "write_bytes_intranet", Unit: "Bytes/s", Threshold: floatPtr(1000), Operator: ">",
			Peak: floatPtr(2000), Points: [][2]float64{{1, 2000}},
		}}},
	}}
	facts := s.DeriveFacts(ev)
	if len(facts) == 0 {
		t.Fatal("expected facts")
	}
	root := s.Classify(facts, ev)
	if root == nil || root.Code == "" || root.Confidence != "high" {
		t.Fatalf("unexpected root cause: %+v", root)
	}
	if recs := s.Recommendations(facts, root, ev); len(recs) == 0 || recs[0].Source != "platform_rule" {
		t.Fatalf("recommendations missing: %+v", recs)
	}
}

func TestStorageEventAlertObservation(t *testing.T) {
	ev := []engine.Evidence{{
		EvidenceID: "ev-st", Type: "metrics", Status: "ok", Purpose: "alert_metric",
		Payload: &evidence.MetricEvidenceResult{Status: evidence.EvidenceStatusOK, EvidenceID: "ev-st", Metrics: []evidence.MetricEvidence{{
			Metric: "backupFailed", Unit: "count",
		}}},
	}}
	facts := New().DeriveFacts(ev)
	if len(facts) != 1 || !strings.Contains(facts[0].Statement, "未返回可查询样本点") {
		t.Fatalf("event fact missing: %+v", facts)
	}
	root := New().Classify(facts, ev)
	if root == nil || root.Code != "storage_resource_alert_event" || root.Confidence != "medium" {
		t.Fatalf("unexpected event root cause: %+v", root)
	}
}

func TestStorageMatchCoversCDMAndDLMNamespaces(t *testing.T) {
	s := New()
	for _, subject := range []engine.DiagnosisSubject{
		{ResourceType: "cdm", Labels: map[string]string{"ces_namespace": "SYS.CDM"}},
		{ResourceType: "dlm", Labels: map[string]string{"ces_namespace": "SYS.DLM"}},
	} {
		if score := s.Match(subject); score <= 0 {
			t.Fatalf("expected storage match for %+v, got %d", subject, score)
		}
	}
}
