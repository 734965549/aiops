package dms

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func float64p(v float64) *float64 { return &v }

func TestMatchDMSAlerts(t *testing.T) {
	for _, metric := range []string{"current_partitions", "group_msgs", "messages_remained", "topic_messages_remained", "consumer_messages_remained", "network_bandwidth_usage"} {
		if score := New().Match(engine.DiagnosisSubject{MetricCode: "SYS.DMS/" + metric}); score != matchBaseScore {
			t.Fatalf("%s must match: %d", metric, score)
		}
	}
	if score := New().Match(engine.DiagnosisSubject{MetricCode: "SYS.DMS/group_msgs", ResourceType: "dms"}); score != matchBaseScore+10 {
		t.Fatalf("dms resource type must add confidence: %d", score)
	}
	if New().Match(engine.DiagnosisSubject{MetricCode: "SYS.DMS/unknown"}) != 0 {
		t.Fatal("unknown DMS metric must not match")
	}
	if New().Match(engine.DiagnosisSubject{MetricCode: "SYS.DCS/memory_usage"}) != 0 {
		t.Fatal("non-DMS namespace must not match")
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
	companions := CompanionMetrics("current_partitions")
	if len(companions) != len(companionOrder)-1 {
		t.Fatalf("current_partitions alert companions mismatch: %+v", companions)
	}
	for _, spec := range companions {
		if spec.Namespace != "SYS.DMS" || spec.Period != 300 {
			t.Fatalf("DMS companion namespace/period mismatch: %+v", spec)
		}
		if len(spec.DimensionKeys) != 1 || spec.DimensionKeys[0] != "kafka_instance_id" {
			t.Fatalf("DMS companions must query kafka_instance scope only: %+v", spec)
		}
		if spec.Metric == "current_partitions" {
			t.Fatalf("alert metric must not be duplicated as companion: %+v", companions)
		}
	}
}

func TestDeriveFactsAndClassify(t *testing.T) {
	threshold := 300.0
	items := []engine.Evidence{{
		EvidenceID: "ev-dms-partitions-1", Type: "metrics", Purpose: "alert_metric", Status: "ok",
		Payload: &evidence.MetricEvidenceResult{
			Status: evidence.EvidenceStatusOK,
			Metrics: []evidence.MetricEvidence{{
				Namespace: "SYS.DMS", Metric: "current_partitions", Unit: "count",
				Threshold: &threshold, Operator: ">", Peak: float64p(360), Last: float64p(350),
			}},
		},
	}}
	facts := New().DeriveFacts(items)
	if len(facts) == 0 || facts[0].Kind != "dms_alert_metric_breach" {
		t.Fatalf("DMS breach fact missing: %+v", facts)
	}
	rc := New().Classify(facts, items)
	if rc == nil || rc.Code != "dms_partition_count_high" || rc.Confidence != "high" {
		t.Fatalf("partition breach must classify partition count high: %+v", rc)
	}

	backlogThreshold := 10000.0
	backlog := []engine.Evidence{{
		EvidenceID: "ev-dms-backlog-1", Type: "metrics", Purpose: "alert_metric", Status: "ok",
		Payload: &evidence.MetricEvidenceResult{
			Status: evidence.EvidenceStatusOK,
			Metrics: []evidence.MetricEvidence{{
				Namespace: "SYS.DMS", Metric: "group_msgs", Unit: "count",
				Threshold: &backlogThreshold, Operator: ">", Peak: float64p(15000), Last: float64p(12000),
			}},
		},
	}}
	backlogRC := New().Classify(nil, backlog)
	if backlogRC == nil || backlogRC.Code != "dms_message_backlog_high" {
		t.Fatalf("group_msgs breach must classify backlog: %+v", backlogRC)
	}
	if !strings.Contains(backlogRC.Summary, "仍需") {
		t.Fatalf("backlog classification must keep driver undetermined: %s", backlogRC.Summary)
	}
}

func TestCompanionFactAndMissingEvidence(t *testing.T) {
	items := []engine.Evidence{{
		EvidenceID: "ev-dms-companion-1", Type: "metrics", Purpose: "resource_saturation", Status: "ok",
		Payload: &evidence.MetricEvidenceResult{
			Status: evidence.EvidenceStatusOK,
			Metrics: []evidence.MetricEvidence{{
				Namespace: "SYS.DMS", Metric: "group_msgs", Unit: "count",
				Peak: float64p(12000), Last: float64p(8000),
			}},
		},
	}}
	facts := New().DeriveFacts(items)
	if len(facts) != 1 || facts[0].Kind != "dms_companion_metric" {
		t.Fatalf("companion fact missing: %+v", facts)
	}
	if !strings.Contains(facts[0].Statement, "消费组堆积消息数") {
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
