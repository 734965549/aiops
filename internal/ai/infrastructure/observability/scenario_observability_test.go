package observability

import (
	"context"
	"strings"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
)

func TestTraceCollectorServiceScopeWithoutCoordinates(t *testing.T) {
	searcher := &fakeTraceSearcher{spansByAccount: map[string][]obsdomain.TraceSpan{
		"acc-signoz": {
			{TraceID: "tr-1", SpanID: "span-entry", Service: "payment-service", Operation: "POST /pay", StartTime: 1700000050, DurationMS: 900},
			{TraceID: "tr-1", SpanID: "span-err", ParentSpanID: "span-entry", Service: "payment-service", Operation: "charge", StartTime: 1700000100, DurationMS: 500, Error: true},
		},
	}}
	collector := NewTraceCollector(
		&fakeTraceAccountLister{accounts: traceTestAccounts()}, searcher,
		&fakeApplicationLogAccess{}, nil, 0,
	)
	q := aiapp.TraceEvidenceCollectQuery{
		AccountID: "acc-cloud", From: 1700000000, To: 1700003600,
		ServiceCandidates: []string{"payment-service"}, ServiceScope: true,
	}
	result, err := collector.CollectTraces(context.Background(), "u-1", q)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("service-scope trace must succeed without coordinates: status=%s reason=%s", result.Status, result.Reason)
	}
	if len(result.Spans) != 2 {
		t.Fatalf("expected service spans: %+v", result.Spans)
	}
	if result.Query == nil || result.Query.MatchBasis != evidence.TraceMatchServiceScope {
		t.Fatalf("match basis must be service_scope: %+v", result.Query)
	}
	for _, span := range result.Spans {
		if span.ServerAddressMatch != evidence.TraceMatchServiceScope {
			t.Fatalf("span match basis wrong: %+v", span)
		}
	}
}

func TestTraceCollectorServiceScopePodFallback(t *testing.T) {
	searcher := &fakeTraceSearcher{spansByAccount: map[string][]obsdomain.TraceSpan{
		"acc-signoz": {
			{TraceID: "tr-1", SpanID: "span-pod", Service: "payment-service", Operation: "POST /pay", StartTime: 1700000100, DurationMS: 500},
		},
	}}
	collector := NewTraceCollector(
		&fakeTraceAccountLister{accounts: traceTestAccounts()}, searcher,
		&fakeApplicationLogAccess{}, nil, 0,
	)
	q := aiapp.TraceEvidenceCollectQuery{
		AccountID: "acc-cloud", From: 1700000000, To: 1700003600, ServiceScope: true,
		WorkloadScopes: []aiapp.ApplicationLogWorkloadScope{{
			Namespace: "prod", WorkloadKind: "BarePod", WorkloadName: "pod", PodName: "payment-0",
		}},
	}
	result, err := collector.CollectTraces(context.Background(), "u-1", q)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK || len(result.Spans) != 1 {
		t.Fatalf("pod fallback trace result wrong: %+v", result)
	}
	if result.Spans[0].SourcePod != "payment-0" {
		t.Fatalf("pod scoped hit must record source_pod: %+v", result.Spans[0])
	}
	if len(searcher.queries) == 0 || searcher.queries[0].ResourceAttributes["k8s.pod.name"] != "payment-0" {
		t.Fatalf("expected pod-scoped attribute query: %+v", searcher.queries)
	}
}

type podFallbackLogSearcher struct {
	queries []obsdomain.LogQuery
}

func (p *podFallbackLogSearcher) SearchLogs(_ context.Context, _ obsapp.Actor, q obsdomain.LogQuery) (*obsapp.LogSearchResult, error) {
	p.queries = append(p.queries, q)
	if q.ResourceAttributes["k8s.pod.name"] == "payment-0" {
		return &obsapp.LogSearchResult{Entries: []obsdomain.LogEntry{
			{Timestamp: 1700000100, Level: "error", Service: "payment-service", Message: "connection reset"},
		}}, nil
	}
	return &obsapp.LogSearchResult{}, nil
}

func TestApplicationLogCollectorPodFallback(t *testing.T) {
	searcher := &podFallbackLogSearcher{}
	collector := NewApplicationLogCollector(
		&fakeLogAccountLister{accounts: applicationLogTestAccounts()}, searcher,
		&fakeApplicationLogAccess{}, 0,
	)
	q := aiapp.ApplicationLogCollectQuery{
		From: 1700000000, To: 1700003600,
		WorkloadScopes: []aiapp.ApplicationLogWorkloadScope{{
			Namespace: "prod", WorkloadKind: "BarePod", WorkloadName: "pod", PodName: "payment-0",
		}},
	}
	result, err := collector.CollectApplicationLogs(context.Background(), "u-1", q)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if result.Status != aiapp.EvidenceStatusOK || len(result.Entries) != 1 {
		t.Fatalf("pod fallback result wrong: %+v", result)
	}
	if result.Entries[0].MatchedPod != "payment-0" {
		t.Fatalf("entry must carry matched_pod: %+v", result.Entries[0])
	}
	if len(searcher.queries) != 1 || searcher.queries[0].ResourceAttributes["k8s.pod.name"] != "payment-0" ||
		!strings.Contains(searcher.queries[0].ResourceAttributes["k8s.namespace.name"], "prod") {
		t.Fatalf("expected k8s pod attribute query: %+v", searcher.queries)
	}
	if result.Query == nil || len(result.Query.WorkloadScopes) != 1 {
		t.Fatalf("pod-only scope must be recorded in query context: %+v", result.Query)
	}
}
