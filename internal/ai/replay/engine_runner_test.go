package replay

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/internal/ai/scenario/pglongtx"
)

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
