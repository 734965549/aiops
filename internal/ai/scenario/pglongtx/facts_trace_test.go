package pglongtx

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/evidence"
)

func TestTraceFactsK8sCorroboration(t *testing.T) {
	trace := &evidence.TraceEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-tr",
		Spans: []evidence.TraceDBSpan{{
			TraceID: "tr-1", SpanID: "span-db", Service: "jgcloud-usage", Operation: "UPDATE usage",
			StartUnix: 1700000100, DurationMS: 500, DBName: "usage",
			ServerAddressMatch: evidence.TraceMatchPrivateIPLiteral,
			Corroboration:      evidence.TraceCorroborationK8sAttributes,
			SourceNamespace:    "prod", SourceWorkload: "usage-server",
			Entry:        &evidence.TraceSpanRef{SpanID: "span-entry", Service: "jgcloud-usage", Operation: "POST /orders"},
			LongestChild: &evidence.TraceSpanRef{SpanID: "span-db", Service: "jgcloud-usage", Operation: "UPDATE usage", DurationMS: 500},
		}},
	}
	facts := traceFacts(trace)
	if len(facts) != 1 {
		t.Fatalf("exactly one fact per hit span: %+v", facts)
	}
	fact := facts[0]
	if fact.Kind != "call_chain_trace" || fact.Pointer != "/spans/0" || len(fact.EvidenceIDs) != 1 || fact.EvidenceIDs[0] != "ev-tr" {
		t.Fatalf("fact envelope wrong: %+v", fact)
	}
	for _, want := range []string{"prod/usage-server", "k8s 资源属性锚定", "POST /orders", "UPDATE usage", "500ms", "usage", "tr-1", "不采集 db.statement"} {
		if !strings.Contains(fact.Statement, want) {
			t.Errorf("statement missing %q: %s", want, fact.Statement)
		}
	}
	// 安全红线：事实文本绝不出现 IP 形态内容。
	if strings.Contains(fact.Statement, "10.0.") || strings.Contains(fact.Statement, "192.168.") {
		t.Fatalf("ip literal must never enter fact statements: %s", fact.Statement)
	}
}

func TestTraceFactsServiceNameOnlyIsHonest(t *testing.T) {
	trace := &evidence.TraceEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-tr",
		Spans: []evidence.TraceDBSpan{{
			TraceID: "tr-1", SpanID: "span-db", Service: "svc", Operation: "SELECT x",
			Corroboration: evidence.TraceCorroborationServiceNameOnly,
		}},
	}
	facts := traceFacts(trace)
	if len(facts) != 1 {
		t.Fatalf("one fact expected: %+v", facts)
	}
	if !strings.Contains(facts[0].Statement, "仅依赖自报 service.name") {
		t.Fatalf("service-name-only identity must be honestly annotated: %s", facts[0].Statement)
	}
	if strings.Contains(facts[0].Statement, "k8s 资源属性锚定") {
		t.Fatalf("must not claim infrastructure identity: %s", facts[0].Statement)
	}
}

func TestTraceFactsNilAndNonOK(t *testing.T) {
	if facts := traceFacts(nil); facts != nil {
		t.Fatal("nil evidence yields no facts")
	}
	if facts := traceFacts(&evidence.TraceEvidenceResult{Status: evidence.EvidenceStatusError, EvidenceID: "ev-tr"}); facts != nil {
		t.Fatal("non-ok evidence yields no facts")
	}
	if facts := traceFacts(&evidence.TraceEvidenceResult{Status: evidence.EvidenceStatusOK, Spans: []evidence.TraceDBSpan{{TraceID: "tr"}}}); facts != nil {
		t.Fatal("unpersisted evidence (no evidence id) yields no facts")
	}
}
