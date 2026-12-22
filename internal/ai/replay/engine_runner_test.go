package replay

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/internal/ai/scenario/pglongtx"
)

func TestMetricFixturePurposeMirrorsProductionEnvelopes(t *testing.T) {
	c, err := LoadCase("../../../testdata/replay/cases/ecs-mem-high-001.yaml")
	if err != nil {
		t.Fatal(err)
	}
	items, err := prefetchEngineEvidence(c, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("metric fixture count mismatch: %+v", items)
	}
	byMetric := map[string]engine.Evidence{}
	for _, item := range items {
		payload, ok := item.Payload.(*evidence.MetricEvidenceResult)
		if !ok || len(payload.Metrics) != 1 {
			t.Fatalf("metric payload shape wrong: %+v", item.Payload)
		}
		byMetric[payload.Metrics[0].Metric] = item
	}
	mainItem := byMetric["mem_util"]
	mainPayload := mainItem.Payload.(*evidence.MetricEvidenceResult)
	if mainItem.Purpose != "alert_metric" || mainPayload.Metrics[0].Threshold == nil || mainPayload.Metrics[0].Operator != ">" {
		t.Fatalf("alert metric fixture must keep threshold/operator and alert purpose: %+v", mainItem)
	}
	firstPayload := items[0].Payload.(*evidence.MetricEvidenceResult)
	if firstPayload.Metrics[0].Metric != "mem_util" || items[0].EvidenceID != "ev-replay-metrics-1" {
		t.Fatalf("alert metric must receive deterministic first evidence id: %+v", items[0])
	}
	for _, metric := range []string{"cpu_util", "disk_util"} {
		item := byMetric[metric]
		payload := item.Payload.(*evidence.MetricEvidenceResult)
		if item.Purpose != "resource_saturation" || payload.Metrics[0].Threshold != nil || payload.Metrics[0].Operator != "" {
			t.Fatalf("companion %s must mirror production purpose and cleared threshold: %+v", metric, item)
		}
	}
}

// TestTraceFixtureDecodesAndDerivesFacts 验证 P1-4b 回放链路：
// trace_evidence 夹具能解码进证据载荷，且场景事实推导能消费命中 span。
// 防止夹具格式漂移或 decode 遗漏导致 trace 证据在回放中静默缺席。
func TestTraceFixtureDecodesAndDerivesFacts(t *testing.T) {
	c, err := LoadCase("../../../testdata/replay/cases/pg-long-tx-trace-001.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if c.Evidence.PostgresActivity == nil || len(c.Evidence.PostgresActivity.TraceEvidence) == 0 {
		t.Fatal("trace fixture must be present in the case file")
	}
	activity, err := decodePostgresActivityFixture(c.Evidence.PostgresActivity, c.Alert.ResourceID)
	if err != nil {
		t.Fatal(err)
	}
	trace := activity.TraceEvidence
	if trace == nil || trace.EvidenceID != "ev-replay-postgres-trace-1" || len(trace.Spans) != 1 {
		t.Fatalf("trace evidence not decoded: %+v", trace)
	}
	span := trace.Spans[0]
	if span.Corroboration != evidence.TraceCorroborationK8sAttributes || span.ServerAddressMatch != evidence.TraceMatchPrivateIPLiteral {
		t.Fatalf("corroboration/match basis lost in decode: %+v", span)
	}
	if span.Entry == nil || span.Entry.Operation != "POST /internal/usage/collect" {
		t.Fatalf("entry span lost in decode: %+v", span.Entry)
	}
	// 场景事实推导必须消费命中 span（入口/最长子 span/身份佐证进入事实文本）。
	scenario := &pglongtx.Scenario{}
	facts := scenario.DeriveFacts([]engine.Evidence{{
		EvidenceID: activity.EvidenceID, Type: "postgres_activity",
		Subject: c.Alert.ResourceID, Status: string(activity.Status), Payload: activity,
	}})
	joined := ""
	traceFactCount := 0
	for _, fact := range facts {
		joined += fact.Statement + "\n"
		if fact.Kind == "call_chain_trace" {
			traceFactCount++
		}
	}
	if traceFactCount == 0 {
		t.Fatalf("trace facts must be derived from the replay fixture: %+v", facts)
	}
	for _, want := range []string{"POST /internal/usage/collect", "UPDATE usage_records", "k8s 资源属性锚定", "billing/usage-collector"} {
		if !strings.Contains(joined, want) {
			t.Errorf("trace fact missing %q: %s", want, joined)
		}
	}
	// 夹具与事实文本都不得出现私网 IP 原文形态。
	if strings.Contains(joined, "10.0.") || strings.Contains(joined, "192.168.") {
		t.Fatalf("ip literal must never enter derived facts: %s", joined)
	}
}

func TestCitedEvidenceTypesUsesExactEvidenceIDToken(t *testing.T) {
	items := []engine.Evidence{
		{EvidenceID: "ev-replay-metrics-1", Type: "metrics", Status: "ok"},
		{EvidenceID: "ev-replay-postgres-1", Type: "postgres_activity", Status: "ok"},
		{EvidenceID: "ev-replay-failed-1", Type: "application_log", Status: "error"},
	}
	if got := citedEvidenceTypes("只看 ev-replay-metrics-10 不能误算前缀证据", items); len(got) != 0 {
		t.Fatalf("prefix evidence id must not count as citation: %v", got)
	}
	got := citedEvidenceTypes("指标依据 (ev-replay-metrics-1)，会话依据 ev-replay-postgres-1；失败证据 ev-replay-failed-1 不计", items)
	if len(got) != 2 || got[0] != "metrics" || got[1] != "postgres_activity" {
		t.Fatalf("cited types mismatch: %v", got)
	}
}

func TestCheckEngineTurnMustCiteTypesFinalTurnOnly(t *testing.T) {
	c := &Case{
		Turns:  []Turn{{Question: "first"}, {Question: "final"}},
		Expect: Expectations{MustCiteTypes: []string{"metrics", "postgres_activity"}},
	}
	result := &CaseResult{}
	out := &engine.LoopOutput{FinalText: "概念性解释"}
	checkEngineTurn(result, c, 0, out, nil)
	if len(result.Failures) != 0 {
		t.Fatalf("non-final turn must not enforce must_cite_types: %+v", result.Failures)
	}
	checkEngineTurn(result, c, 1, out, []string{"metrics"})
	if len(result.Failures) != 1 || !strings.Contains(result.Failures[0], "missing cited evidence type postgres_activity") {
		t.Fatalf("final turn missing citation must fail deterministically: %+v", result.Failures)
	}
}

func TestRunEngineCasePopulatesCitedTypes(t *testing.T) {
	c, err := LoadCase("../../../testdata/replay/cases/ecs-mem-high-001.yaml")
	if err != nil {
		t.Fatal(err)
	}
	result, err := RunEngineCase(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Turns) != 1 {
		t.Fatalf("unexpected turn count: %+v", result.Turns)
	}
	found := false
	for _, typ := range result.Turns[0].CitedTypes {
		if typ == "metrics" {
			found = true
		}
	}
	if !found {
		t.Fatalf("metrics citation must be recorded in turn result: %+v", result.Turns[0])
	}
}
