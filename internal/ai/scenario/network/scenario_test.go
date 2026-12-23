package network

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func floatPtr(v float64) *float64 { return &v }

func TestNetworkMatchAndEvidencePlan(t *testing.T) {
	s := New()
	subject := engine.DiagnosisSubject{
		ResourceType: "vpc", MetricCode: "SYS.VPC/upstream_bandwidth_usage",
		Labels: map[string]string{"ces_namespace": "SYS.VPC", "metric_name": "upstream_bandwidth_usage"},
	}
	if score := s.Match(subject); score <= 0 {
		t.Fatalf("expected network match, got %d", score)
	}
	if score := s.Match(engine.DiagnosisSubject{ResourceType: "rds", MetricCode: "SYS.RDS/rds001_cpu_util"}); score != 0 {
		t.Fatalf("rds alert must not match network scenario: %d", score)
	}
	plan := s.EvidencePlan(subject)
	want := map[string]bool{"metrics": true, "metric_periodicity": true, "recent_changes": true, "application_log": true, "trace": true, "topology": true, "cmdb_topology": true}
	for _, req := range plan {
		delete(want, req.Type)
	}
	if len(want) != 0 {
		t.Fatalf("missing evidence plan items: %v", want)
	}
}

func TestNetworkClassifyAndFacts(t *testing.T) {
	ev := []engine.Evidence{{
		EvidenceID: "ev-net", Type: "metrics", Status: "ok", Purpose: "alert_metric",
		Payload: &evidence.MetricEvidenceResult{Status: evidence.EvidenceStatusOK, EvidenceID: "ev-net", Metrics: []evidence.MetricEvidence{{
			Metric: "upstream_bandwidth_usage", Unit: "%", Threshold: floatPtr(80), Operator: ">",
			Peak: floatPtr(95), Points: [][2]float64{{1, 95}}, BreachPoints: 3, BreachDays: 2,
		}}},
	}}
	facts := New().DeriveFacts(ev)
	if len(facts) == 0 || !strings.Contains(facts[0].Statement, "upstream_bandwidth_usage") {
		t.Fatalf("facts missing metric statement: %+v", facts)
	}
	root := New().Classify(facts, ev)
	if root == nil || root.Code != "network_capacity_saturation" || root.Confidence != "high" {
		t.Fatalf("unexpected root cause: %+v", root)
	}
	recs := New().Recommendations(facts, root, ev)
	if len(recs) == 0 || recs[0].Source != "platform_rule" {
		t.Fatalf("recommendations missing: %+v", recs)
	}
	for _, rec := range recs {
		if strings.Contains(rec.Text, "建议直接修改") {
			t.Fatalf("unsafe recommendation: %s", rec.Text)
		}
	}
}

func TestNetworkMatchCoversVPNNamespace(t *testing.T) {
	s := New()
	subject := engine.DiagnosisSubject{ResourceType: "vpn", Labels: map[string]string{"ces_namespace": "SYS.VPN"}}
	if score := s.Match(subject); score <= 0 {
		t.Fatalf("expected network match for vpn, got %d", score)
	}
}
