package generic

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	aievidencetypes "github.com/734965549/aiops/internal/ai/evidence"
)

func float64ptr(v float64) *float64 { return &v }

func TestMatchAlwaysPositiveLowScore(t *testing.T) {
	s := New()
	if got := s.Match(engine.DiagnosisSubject{}); got <= 0 || got > 20 {
		t.Fatalf("generic must be low positive fallback score: %d", got)
	}
}

func TestEvidencePlanRequiresMetrics(t *testing.T) {
	plan := New().EvidencePlan(engine.DiagnosisSubject{})
	found := false
	for _, req := range plan {
		if req.Type == "metrics" && req.Required {
			found = true
		}
		if req.Type == "recent_changes" && req.Required {
			t.Fatal("recent_changes must stay optional until change source lands")
		}
	}
	if !found {
		t.Fatal("metrics must be required in generic plan")
	}
}

func TestDeriveFactsThresholdBreach(t *testing.T) {
	evidence := []engine.Evidence{{
		EvidenceID: "ev-1", Type: "metrics", Status: "ok",
		Payload: &aievidencetypes.MetricEvidenceResult{Status: aievidencetypes.EvidenceStatusOK, Metrics: []aievidencetypes.MetricEvidence{
			{Metric: "cpu_util", Threshold: float64ptr(80), Peak: float64ptr(91.5), Operator: ">"},
			{Metric: "mem_util", Threshold: float64ptr(80), Peak: float64ptr(40), Operator: ">"},
		}},
	}}
	facts := New().DeriveFacts(evidence)
	if len(facts) != 1 || facts[0].Kind != "threshold_breach" {
		t.Fatalf("expected one breach fact: %+v", facts)
	}
	if len(facts[0].EvidenceIDs) != 1 || facts[0].EvidenceIDs[0] != "ev-1" {
		t.Fatalf("fact must cite evidence: %+v", facts[0])
	}
}

func TestDeriveFactsRejectsNonHighWatermarkRuleDirection(t *testing.T) {
	for _, operator := range []string{"<", "<=", "=", "!=", "", "gt"} {
		evidence := []engine.Evidence{{
			EvidenceID: "ev-1", Type: "metrics", Status: "ok",
			Payload: &aievidencetypes.MetricEvidenceResult{Status: aievidencetypes.EvidenceStatusOK, Metrics: []aievidencetypes.MetricEvidence{
				{Metric: "cpu_util", Threshold: float64ptr(80), Peak: float64ptr(99), Operator: operator},
			}},
		}}
		if facts := New().DeriveFacts(evidence); len(facts) != 0 {
			t.Fatalf("operator %q must not derive high-watermark threshold fact: %+v", operator, facts)
		}
	}
}

func TestDeriveFactsStrictOperatorRequiresPeakAboveThreshold(t *testing.T) {
	evidence := []engine.Evidence{{
		EvidenceID: "ev-1", Type: "metrics", Status: "ok",
		Payload: &aievidencetypes.MetricEvidenceResult{Status: aievidencetypes.EvidenceStatusOK, Metrics: []aievidencetypes.MetricEvidence{
			{Metric: "cpu_util", Threshold: float64ptr(80), Peak: float64ptr(80), Operator: ">"},
		}},
	}}
	if facts := New().DeriveFacts(evidence); len(facts) != 0 {
		t.Fatalf("strict > rule must not treat equal peak as breach: %+v", facts)
	}
	evidence[0].Payload.(*aievidencetypes.MetricEvidenceResult).Metrics[0].Operator = ">="
	facts := New().DeriveFacts(evidence)
	if len(facts) != 1 {
		t.Fatalf(">= rule must treat equal peak as breach: %+v", facts)
	}
	if !strings.Contains(facts[0].Statement, "达到或超过阈值") {
		t.Fatalf(">= fact must not claim strict exceed: %q", facts[0].Statement)
	}
}

func TestDeriveFactsSkipsNonAlertMetricPurpose(t *testing.T) {
	evidence := []engine.Evidence{{
		EvidenceID: "ev-period", Type: "metrics", Status: "ok", Purpose: "metric_periodicity",
		Payload: &aievidencetypes.MetricEvidenceResult{Status: aievidencetypes.EvidenceStatusOK, Metrics: []aievidencetypes.MetricEvidence{
			{Metric: "cpu_util", Threshold: float64ptr(80), Peak: float64ptr(99), Operator: ">"},
		}},
	}}
	if facts := New().DeriveFacts(evidence); len(facts) != 0 {
		t.Fatalf("periodicity evidence must not duplicate alert threshold facts: %+v", facts)
	}
}

func TestDeriveFactsSkipsNonOKEvidence(t *testing.T) {
	evidence := []engine.Evidence{{
		EvidenceID: "ev-1", Type: "metrics", Status: "error",
		Payload: &aievidencetypes.MetricEvidenceResult{Status: aievidencetypes.EvidenceStatusOK, Metrics: []aievidencetypes.MetricEvidence{{Metric: "cpu_util", Threshold: float64ptr(80), Peak: float64ptr(99)}}},
	}}
	if facts := New().DeriveFacts(evidence); len(facts) != 0 {
		t.Fatalf("non-ok evidence must not derive facts: %+v", facts)
	}
}

func TestClassifyAlwaysNil(t *testing.T) {
	if got := New().Classify([]engine.Fact{{Kind: "threshold_breach"}}, nil); got != nil {
		t.Fatalf("generic never classifies deterministically: %+v", got)
	}
}

func TestRecommendationsSourcedPlatformRule(t *testing.T) {
	items := New().Recommendations([]engine.Fact{{Kind: "threshold_breach", Statement: "指标 cpu_util 峰值超过阈值"}}, nil, nil)
	if len(items) != 1 || items[0].Source != "platform_rule" {
		t.Fatalf("recommendation must be platform_rule sourced: %+v", items)
	}
}
