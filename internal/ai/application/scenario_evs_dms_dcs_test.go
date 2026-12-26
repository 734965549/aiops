package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/scenario/dcs"
	"github.com/734965549/aiops/internal/ai/scenario/dms"
	"github.com/734965549/aiops/internal/ai/scenario/evs"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

func scenarioMetricFixture(namespace, metric, unit string, values ...float64) *MetricEvidenceResult {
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
			Namespace: namespace, Metric: metric, Unit: unit, Points: points,
			First: &first, Peak: &peak, Last: &last,
		}},
	}
}

func evsEventAlert() *AlertContext {
	return &AlertContext{
		ID: "a-evs-delete", Name: "EVS事件告警", Severity: "p1", Status: "new",
		ResourceType: "evs", ResourceName: "pvc-volume-1",
		Labels: map[string]string{
			"account_id": "acc-1", "region": "cn-south-1", "project_id": "p-1",
			"record_id": "r-evs-1", "alarm_id": "al-evs-1", "rule_name": "EVS事件告警",
			"ces_namespace": "SYS.EVS", "metric_name": "deleteVolume",
			"resource_id": "vol-1", "cloud_resource_id": "vol-1", "resource_type": "evs",
		},
		Annotations: map[string]any{
			"ces_filter": "average", "ces_threshold": "1", "ces_operator": ">=", "ces_period_s": "1",
		},
		FirstSeenAt: 1700000000, LastSeenAt: 1700000600,
	}
}

func dmsAlert() *AlertContext {
	return &AlertContext{
		ID: "a-dms-partitions", Name: "DMS-kafka-全量告警", Severity: "p0", Status: "new",
		ResourceType: "dms", ResourceName: "xuntian-prd-kafka-001",
		Labels: map[string]string{
			"account_id": "acc-1", "region": "cn-south-1", "project_id": "p-1",
			"record_id": "r-dms-1", "alarm_id": "al-dms-1", "rule_name": "DMS-kafka-全量告警",
			"ces_namespace": "SYS.DMS", "metric_name": "current_partitions",
			"kafka_instance_id": "kafka-1", "cloud_resource_id": "kafka-1", "resource_type": "dms",
		},
		Annotations: map[string]any{
			"ces_filter": "average", "ces_threshold": "90", "ces_operator": ">", "ces_period_s": "1",
		},
		FirstSeenAt: 1700000000, LastSeenAt: 1700000600,
	}
}

func dcsAlert() *AlertContext {
	return &AlertContext{
		ID: "a-dcs-memory", Name: "DCSRedis实例-数据节点", Severity: "p1", Status: "new",
		ResourceType: "dcs", ResourceName: "xuntian-prod-redis-001",
		Labels: map[string]string{
			"account_id": "acc-1", "region": "cn-south-1", "project_id": "p-1",
			"record_id": "r-dcs-1", "alarm_id": "al-dcs-1", "rule_name": "DCSRedis实例-数据节点",
			"ces_namespace": "SYS.DCS", "metric_name": "memory_usage",
			"dcs_instance_id": "dcs-1", "dcs_cluster_redis_node": "node-1",
			"cloud_resource_id": "dcs-1", "resource_type": "dcs",
		},
		Annotations: map[string]any{
			"ces_filter": "average", "ces_threshold": "70", "ces_operator": ">", "ces_period_s": "1",
		},
		FirstSeenAt: 1700000000, LastSeenAt: 1700000600,
	}
}

func TestScenarioGapToolsRegisteredForEVSDMSDCS(t *testing.T) {
	for name, plan := range map[string][]engine.EvidenceRequirement{
		"evs": evs.New().EvidencePlan(engine.DiagnosisSubject{}),
		"dms": dms.New().EvidencePlan(engine.DiagnosisSubject{}),
		"dcs": dcs.New().EvidencePlan(engine.DiagnosisSubject{}),
	} {
		for _, req := range plan {
			if req.GapTool == "" {
				continue
			}
			if _, ok := lookupChatTool(req.GapTool); !ok {
				t.Fatalf("%s declares unregistered gap tool %q", name, req.GapTool)
			}
		}
	}
}

func TestAnalyzeAlertEVSEventClassifiesWithoutFabricatingSamples(t *testing.T) {
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
	collector := &fakeMetricCollectorByMetric{results: map[string]*MetricEvidenceResult{
		"deleteVolume": {Status: EvidenceStatusOK, Metrics: []MetricEvidence{{Namespace: "SYS.EVS", Metric: "deleteVolume", Unit: "count"}}},
	}}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: evsEventAlert()}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetMetricEvidence(collector)
	svc.SetEvidenceSnapshots(&fakeEvidenceSnapshotStore{}, 0)

	out, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{AlertID: "a-evs-delete", IncludeMetrics: true, IncludeLogs: true})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if !strings.Contains(invoker.captured.SystemPrompt, "EVS 诊断约束") {
		t.Fatalf("analyze system prompt must carry evs scenario constraints: %s", invoker.captured.SystemPrompt)
	}
	if out.Diagnosis == nil || out.Diagnosis.scenario != DiagnosisScenarioEVS {
		t.Fatalf("diagnosis scenario must be evs: %+v", out.Diagnosis)
	}
	if out.Diagnosis.RootCause.Code != "evs_volume_delete_event" || out.Diagnosis.RootCause.Status != "confirmed" {
		t.Fatalf("deleteVolume event must classify confirmed: %+v", out.Diagnosis.RootCause)
	}
	foundEventFact := false
	for _, fact := range out.Diagnosis.Facts {
		if strings.Contains(fact.Statement, "事件型") && strings.Contains(fact.Statement, "不臆造") {
			foundEventFact = true
		}
	}
	if !foundEventFact {
		t.Fatalf("event fact must disclose zero-sample semantics: %+v", out.Diagnosis.Facts)
	}
	missing := map[string]bool{}
	for _, item := range out.Diagnosis.MissingEvidence {
		missing[item] = true
	}
	for _, absent := range []string{"recent_changes", "topology", "application_log"} {
		if !missing[absent] {
			t.Fatalf("%s must remain explicit missing evidence: %v", absent, out.Diagnosis.MissingEvidence)
		}
	}
	if len(out.Recommendations) == 0 || len(out.RecommendationItems) == 0 ||
		out.RecommendationItems[0].SourceID != "evs.v1" {
		t.Fatalf("platform recommendations must fill empty model output: %+v", out)
	}
}

func TestAnalyzeAlertDMSPartitionAlertCollectsCompanionsAndClassifies(t *testing.T) {
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
	collector := &fakeMetricCollectorByMetric{results: map[string]*MetricEvidenceResult{
		"current_partitions":         scenarioMetricFixture("SYS.DMS", "current_partitions", "count", 80, 95, 92),
		"group_msgs":                 scenarioMetricFixture("SYS.DMS", "group_msgs", "count", 100, 200, 150),
		"topic_messages_remained":    scenarioMetricFixture("SYS.DMS", "topic_messages_remained", "count", 10, 20, 15),
		"consumer_messages_remained": scenarioMetricFixture("SYS.DMS", "consumer_messages_remained", "count", 5, 8, 7),
		"messages_remained":          scenarioMetricFixture("SYS.DMS", "messages_remained", "count", 300, 400, 350),
		"network_bandwidth_usage":    scenarioMetricFixture("SYS.DMS", "network_bandwidth_usage", "%", 10, 20, 15),
	}}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: dmsAlert()}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetMetricEvidence(collector)
	svc.SetEvidenceSnapshots(&fakeEvidenceSnapshotStore{}, 0)

	out, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{AlertID: "a-dms-partitions", IncludeMetrics: true, IncludeLogs: true})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	for _, metric := range []string{"current_partitions", "group_msgs", "topic_messages_remained", "consumer_messages_remained", "messages_remained", "network_bandwidth_usage"} {
		if !collector.hasMetricQuery(metric) {
			t.Fatalf("DMS metric %s was not collected: %+v", metric, collector.queries)
		}
	}
	for _, q := range collector.queries {
		if q.Namespace != "SYS.DMS" {
			t.Fatalf("DMS query must stay in SYS.DMS: %+v", q)
		}
		if q.Metric != "current_partitions" {
			if len(q.Dimensions) != 1 || q.Dimensions["kafka_instance_id"] != "kafka-1" || q.Period != 300 {
				t.Fatalf("DMS companion must query kafka_instance scope 300s: %+v", q)
			}
		}
	}
	if !strings.Contains(invoker.captured.SystemPrompt, "DMS 诊断约束") {
		t.Fatalf("analyze system prompt must carry dms scenario constraints: %s", invoker.captured.SystemPrompt)
	}
	if out.Diagnosis == nil || out.Diagnosis.scenario != DiagnosisScenarioDMS {
		t.Fatalf("diagnosis scenario must be dms: %+v", out.Diagnosis)
	}
	if out.Diagnosis.RootCause.Code != "dms_partition_count_high" || out.Diagnosis.RootCause.Status != "confirmed" {
		t.Fatalf("partition breach must classify confirmed: %+v", out.Diagnosis.RootCause)
	}
	foundCompanion := false
	for _, fact := range out.Diagnosis.Facts {
		if strings.Contains(fact.Statement, "group_msgs") && strings.Contains(fact.Statement, "伴随指标") {
			foundCompanion = true
		}
	}
	if !foundCompanion {
		t.Fatalf("DMS facts missing companion: %+v", out.Diagnosis.Facts)
	}
	missing := map[string]bool{}
	for _, item := range out.Diagnosis.MissingEvidence {
		missing[item] = true
	}
	for _, absent := range []string{"recent_changes", "application_log", "trace"} {
		if !missing[absent] {
			t.Fatalf("%s must remain explicit missing evidence: %v", absent, out.Diagnosis.MissingEvidence)
		}
	}
	if len(out.RecommendationItems) == 0 || out.RecommendationItems[0].SourceID != "dms.v1" {
		t.Fatalf("recommendation source must be dms.v1: %+v", out.RecommendationItems)
	}
}

func TestAnalyzeAlertDCSMemoryAlertCollectsCompanionsAndClassifies(t *testing.T) {
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
	collector := &fakeMetricCollectorByMetric{results: map[string]*MetricEvidenceResult{
		"memory_usage": scenarioMetricFixture("SYS.DCS", "memory_usage", "%", 60, 85, 75),
		"cpu_usage":    scenarioMetricFixture("SYS.DCS", "cpu_usage", "%", 30, 45, 40),
	}}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: dcsAlert()}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetMetricEvidence(collector)
	svc.SetEvidenceSnapshots(&fakeEvidenceSnapshotStore{}, 0)

	out, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{AlertID: "a-dcs-memory", IncludeMetrics: true, IncludeLogs: true})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	for _, metric := range []string{"memory_usage", "cpu_usage"} {
		if !collector.hasMetricQuery(metric) {
			t.Fatalf("DCS metric %s was not collected: %+v", metric, collector.queries)
		}
	}
	for _, q := range collector.queries {
		if q.Namespace != "SYS.DCS" {
			t.Fatalf("DCS query must stay in SYS.DCS: %+v", q)
		}
		if q.Dimensions["dcs_instance_id"] != "dcs-1" || q.Dimensions["dcs_cluster_redis_node"] != "node-1" {
			t.Fatalf("DCS query must inherit instance/node dims: %+v", q)
		}
		if q.Metric == "cpu_usage" && q.Period != 300 {
			t.Fatalf("DCS companion period must be 300s: %+v", q)
		}
	}
	if !strings.Contains(invoker.captured.SystemPrompt, "DCS 诊断约束") {
		t.Fatalf("analyze system prompt must carry dcs scenario constraints: %s", invoker.captured.SystemPrompt)
	}
	if out.Diagnosis == nil || out.Diagnosis.scenario != DiagnosisScenarioDCS {
		t.Fatalf("diagnosis scenario must be dcs: %+v", out.Diagnosis)
	}
	if out.Diagnosis.RootCause.Code != "dcs_memory_saturation" || out.Diagnosis.RootCause.Status != "confirmed" {
		t.Fatalf("memory breach must classify confirmed: %+v", out.Diagnosis.RootCause)
	}
	foundCompanion := false
	for _, fact := range out.Diagnosis.Facts {
		if strings.Contains(fact.Statement, "cpu_usage") && strings.Contains(fact.Statement, "伴随指标") {
			foundCompanion = true
		}
	}
	if !foundCompanion {
		t.Fatalf("DCS facts missing companion: %+v", out.Diagnosis.Facts)
	}
	missing := map[string]bool{}
	for _, item := range out.Diagnosis.MissingEvidence {
		missing[item] = true
	}
	for _, absent := range []string{"recent_changes", "application_log", "trace"} {
		if !missing[absent] {
			t.Fatalf("%s must remain explicit missing evidence: %v", absent, out.Diagnosis.MissingEvidence)
		}
	}
	if len(out.RecommendationItems) == 0 || out.RecommendationItems[0].SourceID != "dcs.v1" {
		t.Fatalf("recommendation source must be dcs.v1: %+v", out.RecommendationItems)
	}
}

func TestDiagnosisFromEngineOutputEVSDMSDCSScenario(t *testing.T) {
	cases := []struct {
		code string
		want string
	}{
		{"evs_volume_delete_event", DiagnosisScenarioEVS},
		{"dms_message_backlog_high", DiagnosisScenarioDMS},
		{"dcs_memory_saturation", DiagnosisScenarioDCS},
	}
	for _, tc := range cases {
		diagnosis := diagnosisFromEngineOutput(nil, &engine.RootCause{Code: tc.code, Confidence: "high"})
		if diagnosis.scenario != tc.want {
			t.Fatalf("%s scenario marker = %q, want %q", tc.code, diagnosis.scenario, tc.want)
		}
	}
	companionOnly := diagnosisFromEngineOutput([]engine.Fact{{Kind: "dms_companion_metric", Statement: "伴随指标"}}, nil)
	if companionOnly.scenario == DiagnosisScenarioDMS {
		t.Fatal("companion-only facts must not mark dms scenario")
	}
	full := &ChatDiagnosis{scenario: DiagnosisScenarioEVS}
	fillEVSShapingState(full, &chatContextData{EvidenceItems: []EvidenceEnvelope{
		{Type: "metrics", Purpose: "alert_metric", Status: "ok"},
		{Type: "metrics", Purpose: "metric_periodicity", Status: "ok"},
		{Type: "recent_changes", Status: "ok"},
		{Type: "topology", Status: "ok"},
		{Type: "application_log", Status: "ok"},
		{Type: "cmdb_topology", Status: "ok"},
	}})
	if len(full.MissingEvidence) != 0 {
		t.Fatalf("full evs coverage must be empty, got %v", full.MissingEvidence)
	}
}
