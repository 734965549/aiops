package elb

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func float64p(v float64) *float64 { return &v }

func TestMatchELBAlerts(t *testing.T) {
	if score := New().Match(engine.DiagnosisSubject{MetricCode: "SYS.ELB/healthCheckUnhealthy"}); score != matchBaseScore {
		t.Fatalf("healthCheckUnhealthy must match: %d", score)
	}
	if score := New().Match(engine.DiagnosisSubject{MetricCode: "SYS.ELB/m9_abnormal_servers", ResourceType: "elb"}); score != matchBaseScore+10 {
		t.Fatalf("elb resource type must add confidence: %d", score)
	}
	if New().Match(engine.DiagnosisSubject{Labels: map[string]string{
		"ces_namespace": "SYS.ELB", "metric_name": "healthCheckRecovery",
	}}) != matchBaseScore {
		t.Fatal("healthCheckRecovery labels must match")
	}
	if New().Match(engine.DiagnosisSubject{MetricCode: "SYS.ELB/unknown_metric"}) != 0 {
		t.Fatal("unknown ELB metric must not match")
	}
	if New().Match(engine.DiagnosisSubject{MetricCode: "SYS.ECS/cpu_util"}) != 0 {
		t.Fatal("non-ELB namespace must not match")
	}
}

func TestEvidencePlanAndCompanionMetrics(t *testing.T) {
	plan := New().EvidencePlan(engine.DiagnosisSubject{})
	required := map[string]bool{}
	declared := map[string]bool{}
	for _, req := range plan {
		declared[req.Type] = true
		required[req.Type] = req.Required
	}
	for _, typ := range []string{"metrics", "resource_saturation", "metric_periodicity", "recent_changes", "application_log", "trace", "topology"} {
		if !declared[typ] {
			t.Fatalf("%s must be declared in evidence plan: %+v", typ, plan)
		}
	}
	if !required["metrics"] {
		t.Fatalf("metrics must be required: %+v", plan)
	}
	companions := CompanionMetrics("healthCheckUnhealthy")
	if len(companions) != len(companionOrder) {
		t.Fatalf("health event alert should collect all companions: %+v", companions)
	}
	joined := ""
	for _, spec := range companions {
		joined += spec.Aspect + "=" + spec.Metric + "\n"
		if len(spec.DimensionKeys) != 1 || spec.DimensionKeys[0] != "lbaas_instance_id" {
			t.Fatalf("ELB companions must query instance scope only: %+v", spec)
		}
		if spec.Namespace != "SYS.ELB" || spec.Period != 300 {
			t.Fatalf("ELB companion namespace/period mismatch: %+v", spec)
		}
	}
	for _, want := range []string{
		"backend_unhealthy=m9_abnormal_servers", "backend_healthy=ma_normal_servers",
		"ingress_bandwidth=l4_in_bps_usage", "egress_bandwidth=l4_out_bps_usage",
		"concurrent_connections=l4_con_usage", "l7_qps=l7_qps_usage", "l7_concurrent_connections=l7_con_usage",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("companion %s missing: %s", want, joined)
		}
	}
	excluded := CompanionMetrics("m9_abnormal_servers")
	for _, spec := range excluded {
		if spec.Metric == "m9_abnormal_servers" {
			t.Fatalf("alert metric must not be duplicated as companion: %+v", excluded)
		}
	}
}

func eventHealthMetricFixture(metric string) *evidence.MetricEvidenceResult {
	threshold := 1.0
	return &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-elb-health-1",
		Metrics: []evidence.MetricEvidence{{
			Namespace: "SYS.ELB", Metric: metric, Unit: "count",
			Threshold: &threshold, Operator: ">=",
		}},
	}
}

func TestDeriveFactsAndClassifyEventHealthMetrics(t *testing.T) {
	items := []engine.Evidence{{
		EvidenceID: "ev-elb-health-1", Type: "metrics", Purpose: "alert_metric", Status: "ok",
		Payload: eventHealthMetricFixture("healthCheckUnhealthy"),
	}}
	facts := New().DeriveFacts(items)
	if len(facts) != 1 || facts[0].Kind != "elb_health_event_observation" {
		t.Fatalf("event health fact missing: %+v", facts)
	}
	if !strings.Contains(facts[0].Statement, "事件型") || !strings.Contains(facts[0].Statement, "不臆造") {
		t.Fatalf("event fact must disclose no-sample semantics: %s", facts[0].Statement)
	}
	rc := New().Classify(facts, items)
	if rc == nil || rc.Code != "elb_backend_health_abnormal" || rc.Confidence != "high" {
		t.Fatalf("healthCheckUnhealthy must classify abnormal state: %+v", rc)
	}
	if !strings.Contains(rc.Summary, "驱动因") || !strings.Contains(rc.Summary, "仍需") {
		t.Fatalf("classification must keep driver undetermined: %s", rc.Summary)
	}

	recoveryItems := []engine.Evidence{{
		EvidenceID: "ev-elb-recovery-1", Type: "metrics", Purpose: "alert_metric", Status: "ok",
		Payload: eventHealthMetricFixture("healthCheckRecovery"),
	}}
	recoveryRC := New().Classify(nil, recoveryItems)
	if recoveryRC == nil || recoveryRC.Code != "elb_backend_health_recovered" {
		t.Fatalf("healthCheckRecovery must classify recovery event: %+v", recoveryRC)
	}
	if !strings.Contains(recoveryRC.Summary, "不代表根因已查明") {
		t.Fatalf("recovery must not claim root cause: %s", recoveryRC.Summary)
	}
}

func TestDeriveFactsBackendAbnormalAndCompanions(t *testing.T) {
	threshold := 0.0
	primary := &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-m9-1",
		Metrics: []evidence.MetricEvidence{{
			Namespace: "SYS.ELB", Metric: "m9_abnormal_servers", Unit: "piece",
			Threshold: &threshold, Operator: ">", Peak: float64p(1), Last: float64p(1),
			PeakAtLocal: "2026-12-22 15:00:00", BreachPoints: 12,
			BreachDurationSeconds: 3600, LongestBreachSeconds: 3600, BreachEpisodes: 1,
			EvidenceID: "ev-m9-1",
		}},
	}
	companion := &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK,
		Metrics: []evidence.MetricEvidence{
			{Metric: "ma_normal_servers", Unit: "piece", First: float64p(12), Peak: float64p(12), Last: float64p(12), EvidenceID: "ev-ma"},
			{Metric: "l4_in_bps_usage", Unit: "Percent", First: float64p(0.1), Peak: float64p(0.3), Last: float64p(0.2), EvidenceID: "ev-bps"},
		},
	}
	items := []engine.Evidence{
		{EvidenceID: "ev-m9-1", Type: "metrics", Purpose: "alert_metric", Status: "ok", Payload: primary},
		{EvidenceID: "ev-ma", Type: "metrics", Purpose: "resource_saturation", Status: "ok", Payload: companion},
		{EvidenceID: "ev-bps", Type: "metrics", Purpose: "resource_saturation", Status: "ok", Payload: companion},
	}
	facts := New().DeriveFacts(items)
	kinds := map[string]int{}
	joined := ""
	for _, fact := range facts {
		kinds[fact.Kind]++
		joined += fact.Statement + "\n"
	}
	if kinds["elb_alert_metric_breach"] != 1 || kinds["elb_alert_metric_pattern"] != 1 {
		t.Fatalf("primary breach/pattern facts missing: %+v", facts)
	}
	if kinds["elb_companion_metric"] != 2 {
		t.Fatalf("companion facts must be deduplicated per series: %+v", facts)
	}
	if !strings.Contains(joined, "正常后端服务器数") || !strings.Contains(joined, "4 层入带宽使用率") {
		t.Fatalf("companion labels missing: %s", joined)
	}
	rc := New().Classify(facts, items)
	if rc == nil || rc.Code != "elb_backend_health_abnormal" {
		t.Fatalf("m9 breach must classify abnormal backend: %+v", rc)
	}
	if strings.Contains(rc.Summary, "阈值阈值") || !strings.Contains(rc.Summary, "超过阈值 0 个") {
		t.Fatalf("m9 summary wording must be readable and non-duplicated: %s", rc.Summary)
	}
}

func TestClassifyMNormalLowWatermark(t *testing.T) {
	threshold := 0.0
	series := &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-ma-1",
		Metrics: []evidence.MetricEvidence{{
			Namespace: "SYS.ELB", Metric: "ma_normal_servers", Unit: "piece",
			Threshold: &threshold, Operator: "<=", First: float64p(0), Peak: float64p(0), Last: float64p(0),
			BreachPoints: 12, BreachDurationSeconds: 3600, LongestBreachSeconds: 3600, BreachEpisodes: 1,
			EvidenceID: "ev-ma-1",
		}},
	}
	items := []engine.Evidence{{EvidenceID: "ev-ma-1", Type: "metrics", Purpose: "alert_metric", Status: "ok", Payload: series}}
	facts := New().DeriveFacts(items)
	if len(facts) == 0 || facts[0].Kind != "elb_alert_metric_breach" || !strings.Contains(facts[0].Statement, "低于或等于") && !strings.Contains(facts[0].Statement, "<= 0") {
		t.Fatalf("low-watermark breach fact wrong: %+v", facts)
	}
	rc := New().Classify(facts, items)
	if rc == nil || rc.Code != "elb_backend_health_abnormal" {
		t.Fatalf("ma_normal_servers <= 0 must classify abnormal backend: %+v", rc)
	}
	if rc := New().Classify(nil, []engine.Evidence{{EvidenceID: "ev-x", Type: "metrics", Purpose: "alert_metric", Status: "ok",
		Payload: &evidence.MetricEvidenceResult{Status: evidence.EvidenceStatusOK, Metrics: []evidence.MetricEvidence{{
			Metric: "ma_normal_servers", Threshold: &threshold, Operator: ">=", Peak: float64p(0), BreachPoints: 0,
		}}}}}); rc != nil {
		t.Fatalf("non-low-watermark ma_normal_servers must not classify: %+v", rc)
	}
}

func TestClassifyUsageMetricHighWatermarkOnly(t *testing.T) {
	threshold := 90.0
	breach := &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-bps-1",
		Metrics: []evidence.MetricEvidence{{
			Namespace: "SYS.ELB", Metric: "l4_out_bps_usage", Unit: "%",
			Threshold: &threshold, Operator: ">", Peak: float64p(95), Last: float64p(80),
			BreachPoints: 3, BreachDurationSeconds: 900, LongestBreachSeconds: 900, BreachEpisodes: 1,
			EvidenceID: "ev-bps-1",
		}},
	}
	items := []engine.Evidence{{EvidenceID: "ev-bps-1", Type: "metrics", Purpose: "alert_metric", Status: "ok", Payload: breach}}
	rc := New().Classify(nil, items)
	if rc == nil || rc.Code != "elb_bandwidth_saturation" {
		t.Fatalf("l4_out_bps_usage breach must classify bandwidth saturation: %+v", rc)
	}
	noBreach := &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-bps-2",
		Metrics: []evidence.MetricEvidence{{
			Metric: "l4_out_bps_usage", Threshold: &threshold, Operator: ">", Peak: float64p(80),
		}},
	}
	if rc := New().Classify(nil, []engine.Evidence{{EvidenceID: "ev-bps-2", Type: "metrics", Purpose: "alert_metric", Status: "ok", Payload: noBreach}}); rc != nil {
		t.Fatalf("below-threshold usage must not classify: %+v", rc)
	}
	for _, operator := range []string{"<", "<=", "=", "!=", ""} {
		low := &evidence.MetricEvidenceResult{
			Status: evidence.EvidenceStatusOK, EvidenceID: "ev-bps-3",
			Metrics: []evidence.MetricEvidence{{
				Metric: "l4_out_bps_usage", Threshold: &threshold, Operator: operator, Peak: float64p(95), BreachPoints: 3,
			}},
		}
		if rc := New().Classify(nil, []engine.Evidence{{EvidenceID: "ev-bps-3", Type: "metrics", Purpose: "alert_metric", Status: "ok", Payload: low}}); rc != nil {
			t.Fatalf("operator %q must not classify usage saturation: %+v", operator, rc)
		}
	}
}

func TestDeriveFactsPeriodicityAndNoSamplePrimary(t *testing.T) {
	periodicity := &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-period-1",
		Metrics: []evidence.MetricEvidence{{
			Metric: "m9_abnormal_servers", Unit: "piece", Peak: float64p(1), BreachPoints: 5, BreachDays: 4,
			BreachTopHours: "10:00-10:59=2(40.0%)", BreachDurationSeconds: 18000, LongestBreachSeconds: 3600, BreachEpisodes: 4,
			EvidenceID: "ev-period-1",
		}},
	}
	facts := New().DeriveFacts([]engine.Evidence{{EvidenceID: "ev-period-1", Type: "metrics", Purpose: "metric_periodicity", Status: "ok", Payload: periodicity}})
	if len(facts) != 1 || facts[0].Kind != "metric_periodicity_profile" || !strings.Contains(facts[0].Statement, "跨 4 个自然日") {
		t.Fatalf("periodicity fact wrong: %+v", facts)
	}
	if New().Classify(facts, nil) != nil {
		t.Fatal("periodicity-only evidence must not classify alert state")
	}
	zero := &evidence.MetricEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-m9-zero",
		Metrics: []evidence.MetricEvidence{{Metric: "m9_abnormal_servers", Namespace: "SYS.ELB", EvidenceID: "ev-m9-zero"}},
	}
	zeroFacts := New().DeriveFacts([]engine.Evidence{{EvidenceID: "ev-m9-zero", Type: "metrics", Purpose: "alert_metric", Status: "ok", Payload: zero}})
	if len(zeroFacts) != 1 || !strings.Contains(zeroFacts[0].Statement, "未返回可查询样本点") {
		t.Fatalf("zero-point primary must disclose no samples: %+v", zeroFacts)
	}
	if rc := New().Classify(zeroFacts, []engine.Evidence{{EvidenceID: "ev-m9-zero", Type: "metrics", Purpose: "alert_metric", Status: "ok", Payload: zero}}); rc != nil {
		t.Fatalf("zero-point numeric metric must not classify: %+v", rc)
	}
}

func TestMissingEvidenceAndRecommendations(t *testing.T) {
	missing := MissingEvidence([]Evidence{
		{Type: "metrics", Purpose: "alert_metric", Status: "ok"},
		{Type: "metrics", Purpose: "resource_saturation", Status: "ok"},
		{Type: "metrics", Purpose: "metric_periodicity", Status: "ok"},
		{Type: "recent_changes", Status: "ok"},
	})
	want := map[string]bool{"application_log": true, "trace": true, "topology": true, "cmdb_topology": true, "elb_backend_health": true}
	if len(missing) != len(want) {
		t.Fatalf("missing = %v, want %v", missing, want)
	}
	for _, item := range missing {
		if !want[item] {
			t.Fatalf("unexpected missing %s: %v", item, missing)
		}
	}
	full := MissingEvidence([]Evidence{
		{Type: "metrics", Purpose: "alert_metric", Status: "ok"},
		{Type: "metrics", Purpose: "resource_saturation", Status: "ok"},
		{Type: "metrics", Purpose: "metric_periodicity", Status: "ok"},
		{Type: "recent_changes", Status: "ok"},
		{Type: "application_log", Status: "ok"},
		{Type: "trace", Status: "ok"},
		{Type: "elb_backend_health", Status: "ok"},
		{Type: "topology", Status: "ok"},
		{Type: "cmdb_topology", Status: "ok"},
	})
	if len(full) != 0 {
		t.Fatalf("full coverage must be empty: %v", full)
	}
	rc := &engine.RootCause{Code: "elb_backend_health_abnormal", Confidence: "high"}
	recs := New().Recommendations(nil, rc, nil)
	joined := ""
	for _, item := range recs {
		joined += item.Text + "\n"
		if item.Source != "platform_rule" {
			t.Fatalf("recommendation source wrong: %+v", item)
		}
	}
	if !strings.Contains(joined, "不要直接重启") || !strings.Contains(joined, "人工确认") {
		t.Fatalf("recommendations must include safety boundary: %s", joined)
	}
}

func TestClassifyELBBackendHealthNamesUnhealthyResource(t *testing.T) {
	series := &evidence.MetricEvidence{Namespace: "SYS.ELB", Metric: "m9_abnormal_servers", Unit: "count", Threshold: float64p(0), Operator: ">", Peak: float64p(1), Last: float64p(1), EvidenceID: "ev-m9"}
	health := &evidence.ELBBackendHealthResult{
		Status: "ok", EvidenceID: "ev-elb-health", PoolID: "pool-1",
		PoolName:     "k8s_solarai-test_prd-review-platform-17787-3000_TCP-3000",
		ListenerName: "k8s_TCP_3000", ListenerProtocol: "TCP", ListenerPort: 3000,
		Backends: []evidence.ELBBackendHealthMember{{
			MemberID: "member-1", Address: "10.51.3.168", ProtocolPort: 30744,
			InstanceID: "ecs-1", OperatingStatus: "OFFLINE", ReasonCode: "CONNECT_FAILED",
			ResourceName: "gf-ops-pw8eq", ResourceStatus: "active", ClusterName: "gf-ops",
			ResourceGroupName: "生产ecs",
		}},
		UnhealthyCount: 1,
	}
	items := []engine.Evidence{
		{EvidenceID: "ev-m9", Type: "metrics", Purpose: "alert_metric", Status: "ok", Payload: &evidence.MetricEvidenceResult{Status: "ok", EvidenceID: "ev-m9", Metrics: []evidence.MetricEvidence{*series}}},
		{EvidenceID: "ev-elb-health", Type: "elb_backend_health", Status: "ok", Payload: health},
	}
	rc := New().Classify(nil, items)
	if rc == nil || rc.Code != "elb_backend_health_abnormal" {
		t.Fatalf("root cause missing: %+v", rc)
	}
	for _, want := range []string{"gf-ops-pw8eq", "10.51.3.168:30744", "OFFLINE", "CONNECT_FAILED", "active", "gf-ops"} {
		if !strings.Contains(rc.Summary, want) {
			t.Fatalf("root cause summary missing %q: %s", want, rc.Summary)
		}
	}
	if len(rc.EvidenceIDs) < 2 || rc.EvidenceIDs[1] != "ev-elb-health" {
		t.Fatalf("health evidence id missing: %+v", rc.EvidenceIDs)
	}
}
