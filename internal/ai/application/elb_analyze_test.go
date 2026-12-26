package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/scenario/elb"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

func elbTestAlert() *AlertContext {
	return &AlertContext{
		ID: "a-elb-abnormal", Name: "ELB后端主机组异常", Severity: "p0", Status: "new",
		ResourceType: "elb", ResourceName: "elb-ops01",
		Labels: map[string]string{
			"account_id": "acc-1", "region": "cn-south-1", "project_id": "p-1",
			"record_id": "r-elb-1", "alarm_id": "al-elb-1", "rule_name": "ELB后端主机组异常",
			"ces_namespace": "SYS.ELB", "metric_name": "m9_abnormal_servers",
			"lbaas_instance_id": "lb-instance-1", "lbaas_pool_id": "pool-1",
			"cloud_resource_id": "lb-instance-1", "resource_type": "elb",
		},
		Annotations: map[string]any{
			"ces_filter": "average", "ces_threshold": "0", "ces_operator": ">", "ces_period_s": "1",
		},
		FirstSeenAt: 1700000000, LastSeenAt: 1700000600,
	}
}

func elbHealthAlert() *AlertContext {
	alert := elbTestAlert()
	alert.ID = "a-elb-health"
	alert.Labels["metric_name"] = "healthCheckUnhealthy"
	delete(alert.Labels, "lbaas_pool_id")
	alert.Annotations = map[string]any{
		"ces_filter": "average", "ces_threshold": "1", "ces_operator": ">=", "ces_period_s": "300",
	}
	return alert
}

func elbMetricFixture(metric, unit string, values ...float64) *MetricEvidenceResult {
	points := make([][2]float64, 0, len(values))
	for i, value := range values {
		points = append(points, [2]float64{1700000000 + float64(i*300), value})
	}
	first := values[0]
	last := values[len(values)-1]
	peak := values[0]
	for _, value := range values {
		if value > peak {
			peak = value
		}
	}
	return &MetricEvidenceResult{
		Status: EvidenceStatusOK,
		Metrics: []MetricEvidence{{
			Namespace: "SYS.ELB", Metric: metric, Unit: unit, Points: points,
			First: &first, Peak: &peak, Last: &last,
		}},
	}
}

func TestAnalyzeAlertELBCollectsCompanionsAndClassifies(t *testing.T) {
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
	collector := &fakeMetricCollectorByMetric{results: map[string]*MetricEvidenceResult{
		"m9_abnormal_servers": elbMetricFixture("m9_abnormal_servers", "piece", 0, 1, 1),
		"ma_normal_servers":   elbMetricFixture("ma_normal_servers", "piece", 12, 12, 12),
		"l4_in_bps_usage":     elbMetricFixture("l4_in_bps_usage", "Percent", 10, 20, 15),
		"l4_out_bps_usage":    elbMetricFixture("l4_out_bps_usage", "Percent", 5, 8, 6),
		"l4_con_usage":        elbMetricFixture("l4_con_usage", "Percent", 1, 2, 1),
		"l7_qps_usage":        elbMetricFixture("l7_qps_usage", "Percent", 0, 0, 0),
		"l7_con_usage":        elbMetricFixture("l7_con_usage", "Percent", 0, 0, 0),
	}}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: elbTestAlert()}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetMetricEvidence(collector)
	svc.SetEvidenceSnapshots(&fakeEvidenceSnapshotStore{}, 0)

	out, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{AlertID: "a-elb-abnormal", IncludeMetrics: true, IncludeChanges: true, IncludeLogs: true})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	for _, metric := range []string{"m9_abnormal_servers", "ma_normal_servers", "l4_in_bps_usage", "l4_out_bps_usage", "l4_con_usage", "l7_qps_usage", "l7_con_usage"} {
		if !collector.hasMetricQuery(metric) {
			t.Fatalf("ELB metric %s was not collected: %+v", metric, collector.queries)
		}
	}
	for _, q := range collector.queries {
		if q.Namespace != "SYS.ELB" {
			t.Fatalf("ELB query must stay in SYS.ELB: %+v", q)
		}
		if q.Metric == "m9_abnormal_servers" {
			// 告警主指标沿用告警标签维度（pool 级告警保留 pool 坐标）。
			if q.Dimensions["lbaas_instance_id"] != "lb-instance-1" || q.Dimensions["lbaas_pool_id"] != "pool-1" {
				t.Fatalf("ELB primary dims must follow alert labels: %+v", q)
			}
			continue
		}
		if len(q.Dimensions) != 1 || q.Dimensions["lbaas_instance_id"] != "lb-instance-1" {
			t.Fatalf("ELB companion dims must be instance scope: %+v", q)
		}
		if q.Period != 300 {
			t.Fatalf("ELB companion period must be 300s: %+v", q)
		}
	}
	if !strings.Contains(invoker.captured.SystemPrompt, "ELB 诊断约束") {
		t.Fatalf("analyze system prompt must carry elb scenario constraints: %s", invoker.captured.SystemPrompt)
	}
	if _, ok := invoker.captured.Payload["resource_saturation"].(*MetricEvidenceResult); !ok {
		t.Fatalf("provider payload missing companion resource saturation: %#v", invoker.captured.Payload)
	}
	if out.Diagnosis == nil || out.Diagnosis.scenario != DiagnosisScenarioELB {
		t.Fatalf("diagnosis scenario must be elb: %+v", out.Diagnosis)
	}
	if out.Diagnosis.RootCause.Code != "elb_backend_health_abnormal" || out.Diagnosis.RootCause.Status != "confirmed" {
		t.Fatalf("m9 abnormal alert must classify confirmed: %+v", out.Diagnosis.RootCause)
	}
	if !strings.Contains(out.Diagnosis.RootCause.Statement, "异常原因") || !strings.Contains(out.Diagnosis.RootCause.Statement, "仍需") {
		t.Fatalf("root cause must keep driver undetermined: %s", out.Diagnosis.RootCause.Statement)
	}
	foundBreach, foundCompanion := false, false
	for _, fact := range out.Diagnosis.Facts {
		if strings.Contains(fact.Statement, "m9_abnormal_servers") && strings.Contains(fact.Statement, "峰值 1") {
			foundBreach = true
		}
		if strings.Contains(fact.Statement, "正常后端服务器数") && strings.Contains(fact.Statement, "峰值 12") {
			foundCompanion = true
		}
	}
	if !foundBreach || !foundCompanion {
		t.Fatalf("ELB facts missing: %+v", out.Diagnosis.Facts)
	}
	for _, missing := range []string{"application_log", "trace", "topology", "recent_changes"} {
		found := false
		for _, item := range out.Diagnosis.MissingEvidence {
			if item == missing {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing evidence %s not reported: %+v", missing, out.Diagnosis.MissingEvidence)
		}
	}
	if len(out.Recommendations) == 0 || len(out.RecommendationItems) == 0 {
		t.Fatalf("platform recommendations must fill empty model output: %+v", out)
	}
	if out.RecommendationItems[0].SourceType != RecommendationSourcePlatformRule || out.RecommendationItems[0].SourceID != "elb.v1" {
		t.Fatalf("recommendation source must be elb.v1: %+v", out.RecommendationItems[0])
	}
}

func TestAnalyzeAlertELBHealthEventWithZeroPoints(t *testing.T) {
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
	collector := &fakeMetricCollectorByMetric{results: map[string]*MetricEvidenceResult{
		"healthCheckUnhealthy": {Status: EvidenceStatusOK, Metrics: []MetricEvidence{{Namespace: "SYS.ELB", Metric: "healthCheckUnhealthy", Unit: "count"}}},
		"ma_normal_servers":    elbMetricFixture("ma_normal_servers", "piece", 12, 12, 12),
		"l4_in_bps_usage":      elbMetricFixture("l4_in_bps_usage", "Percent", 10, 20, 15),
		"l4_out_bps_usage":     elbMetricFixture("l4_out_bps_usage", "Percent", 5, 8, 6),
		"l4_con_usage":         elbMetricFixture("l4_con_usage", "Percent", 1, 2, 1),
		"m9_abnormal_servers":  elbMetricFixture("m9_abnormal_servers", "piece", 0, 0, 0),
	}}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: elbHealthAlert()}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetMetricEvidence(collector)
	svc.SetEvidenceSnapshots(&fakeEvidenceSnapshotStore{}, 0)

	out, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{AlertID: "a-elb-health", IncludeMetrics: true})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	for _, metric := range []string{"healthCheckUnhealthy", "m9_abnormal_servers", "ma_normal_servers", "l4_in_bps_usage", "l4_out_bps_usage", "l4_con_usage", "l7_qps_usage", "l7_con_usage"} {
		if !collector.hasMetricQuery(metric) {
			t.Fatalf("ELB health alert metric %s was not collected: %+v", metric, collector.queries)
		}
	}
	if out.Diagnosis == nil || out.Diagnosis.RootCause.Code != "elb_backend_health_abnormal" {
		t.Fatalf("healthCheckUnhealthy event must classify abnormal: %+v", out.Diagnosis)
	}
	foundEventFact := false
	for _, fact := range out.Diagnosis.Facts {
		if strings.Contains(fact.Statement, "事件型") && strings.Contains(fact.Statement, "未返回可查询样本点") {
			foundEventFact = true
		}
	}
	if !foundEventFact {
		t.Fatalf("event metric fact must disclose zero-sample semantics: %+v", out.Diagnosis.Facts)
	}
}

func TestDiagnosisFromEngineOutputELBScenario(t *testing.T) {
	rc := &engine.RootCause{
		Code: "elb_backend_health_abnormal", Confidence: "high",
		Summary: "ELB 健康检查异常告警已确认触发", EvidenceIDs: []string{"ev-elb-1"},
	}
	diagnosis := diagnosisFromEngineOutput(nil, rc)
	if diagnosis.scenario != DiagnosisScenarioELB {
		t.Fatalf("elb scenario marker must be set, got %q", diagnosis.scenario)
	}
	companionOnly := diagnosisFromEngineOutput([]engine.Fact{{Kind: "elb_companion_metric", Statement: "伴随指标"}}, nil)
	if companionOnly.scenario == DiagnosisScenarioELB {
		t.Fatal("companion-only facts must not mark elb scenario")
	}
	full := &ChatDiagnosis{scenario: DiagnosisScenarioELB}
	fillELBShapingState(full, &chatContextData{EvidenceItems: []EvidenceEnvelope{
		{Type: "metrics", Purpose: "alert_metric", Status: "ok"},
		{Type: "metrics", Purpose: "resource_saturation", Status: "ok"},
		{Type: "metrics", Purpose: "metric_periodicity", Status: "ok"},
		{Type: "recent_changes", Status: "ok"},
		{Type: "application_log", Status: "ok"},
		{Type: "trace", Status: "ok"},
		{Type: "topology", Status: "ok"},
		{Type: "cmdb_topology", Status: "ok"},
		{Type: "elb_backend_health", Status: "ok"},
	}})
	if len(full.MissingEvidence) != 0 {
		t.Fatalf("full elb coverage must be empty, got %v", full.MissingEvidence)
	}
	partial := &ChatDiagnosis{scenario: DiagnosisScenarioELB}
	fillELBShapingState(partial, &chatContextData{EvidenceItems: []EvidenceEnvelope{
		{Type: "metrics", Purpose: "alert_metric", Status: "ok"},
	}})
	missing := map[string]bool{}
	for _, item := range partial.MissingEvidence {
		missing[item] = true
	}
	for _, absent := range []string{"application_log", "trace", "topology", "recent_changes", "resource_saturation", "metric_periodicity"} {
		if !missing[absent] {
			t.Fatalf("%s must remain explicit missing evidence: %v", absent, partial.MissingEvidence)
		}
	}
}

func TestELBReplayCaseRegisteredScenario(t *testing.T) {
	if elb.New().Code() != "elb" {
		t.Fatal("unexpected elb scenario code")
	}
}
