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

func TestClassifyPhenomenonLevelRootCause(t *testing.T) {
	if got := New().Classify(nil, nil); got != nil {
		t.Fatalf("no facts must stay undetermined: %+v", got)
	}
	got := New().Classify([]engine.Fact{{Kind: "threshold_breach", EvidenceIDs: []string{"ev-1"}}}, nil)
	if got == nil || got.Code != "metric_threshold_breach" || got.Confidence != "medium" {
		t.Fatalf("threshold breach must classify as phenomenon-level root cause: %+v", got)
	}
	if len(got.EvidenceIDs) != 1 || got.EvidenceIDs[0] != "ev-1" {
		t.Fatalf("root cause must cite evidence: %+v", got)
	}
	periodic := New().Classify([]engine.Fact{{Kind: "threshold_breach"}, {Kind: "metric_periodicity"}}, nil)
	if periodic == nil || periodic.Code != "metric_periodic_breach" {
		t.Fatalf("periodic breach must classify distinctly: %+v", periodic)
	}
	// 仅有周期画像而无越限事实不产出根因分类。
	if only := New().Classify([]engine.Fact{{Kind: "metric_periodicity"}}, nil); only != nil {
		t.Fatalf("periodicity alone must not classify root cause: %+v", only)
	}
}

func TestRecommendationsSourcedPlatformRule(t *testing.T) {
	items := New().Recommendations([]engine.Fact{{Kind: "threshold_breach", Statement: "指标 cpu_util 峰值超过阈值"}}, nil, nil)
	if len(items) < 1 {
		t.Fatal("expected at least one recommendation")
	}
	for _, item := range items {
		if item.Source != "platform_rule" {
			t.Fatalf("recommendation must be platform_rule sourced: %+v", item)
		}
	}
	// 变更/拓扑事实必须触发对应建议。
	rich := New().Recommendations([]engine.Fact{
		{Kind: "threshold_breach", Statement: "指标 cpu_util 峰值超过阈值"},
		{Kind: "recent_changes_window", Statement: "告警前窗口内存在 1 项相关变更候选"},
		{Kind: "cmdb_topology_context", Statement: "CMDB 拓扑证据覆盖 2 个资源节点"},
	}, nil, nil)
	joined := ""
	for _, item := range rich {
		joined += item.Text + "\n"
	}
	if !strings.Contains(joined, "变更时间线") || !strings.Contains(joined, "上下游") {
		t.Fatalf("change/topology recommendations missing: %s", joined)
	}
}

func TestDeriveFactsRecentChangesAndTopology(t *testing.T) {
	evidence := []engine.Evidence{
		{EvidenceID: "ev-chg", Type: "recent_changes", Status: "ok", Payload: map[string]any{
			"status": "ok", "items": []map[string]any{{"change_id": "chg-1"}},
		}},
		{EvidenceID: "ev-topo", Type: "cmdb_topology", Status: "ok", Payload: map[string]any{
			"status": "ok", "nodes": []map[string]any{{"resource_id": "r1"}}, "edges": []map[string]any{{"edge_id": "e1"}},
		}},
	}
	facts := New().DeriveFacts(evidence)
	kinds := map[string]string{}
	for _, f := range facts {
		kinds[f.Kind] = f.Statement
	}
	if !strings.Contains(kinds["recent_changes_window"], "1 项相关变更候选") {
		t.Fatalf("recent changes fact missing: %+v", facts)
	}
	if !strings.Contains(kinds["cmdb_topology_context"], "1 个资源节点、1 条 T1+ 关系边") {
		t.Fatalf("cmdb topology fact missing: %+v", facts)
	}
}
