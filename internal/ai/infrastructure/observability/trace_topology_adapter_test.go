package observability

import (
	"context"
	"errors"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeTracesSearcher struct {
	result *obsapp.TraceQueryResult
	err    error
	gotQ   obsdomain.TraceQuery
}

func (f *fakeTracesSearcher) QueryTraces(_ context.Context, _ obsapp.Actor, q obsdomain.TraceQuery) (*obsapp.TraceQueryResult, error) {
	f.gotQ = q
	return f.result, f.err
}

type fakeTopologyQuerier struct {
	result *obsapp.TopologyQueryResult
	err    error
	gotQ   obsdomain.TopologyQuery
}

func (f *fakeTopologyQuerier) QueryTopology(_ context.Context, _ obsapp.Actor, q obsdomain.TopologyQuery) (*obsapp.TopologyQueryResult, error) {
	f.gotQ = q
	return f.result, f.err
}

func accountSnapshot() *obsdomain.AccountSnapshot {
	return &obsdomain.AccountSnapshot{AccountID: "acc-1", OwnerTeam: "sre"}
}

func TestTraceSearchOKWhitelistAndWindow(t *testing.T) {
	searcher := &fakeTracesSearcher{result: &obsapp.TraceQueryResult{
		EvidenceID: "ev-t1",
		Spans: []obsdomain.TraceSpan{
			{TraceID: "tr-1", SpanID: "sp-1", Service: "payment", Operation: "charge",
				StartTime: 100, DurationMS: 800, Status: "error", Error: true, ErrorSummary: "timeout",
				Attributes: map[string]string{"server.address": "10.0.0.1"}}, // attributes 不得泄露到 AI 侧
		},
	}}
	adapter := NewTraceSearchAdapter(searcher, &fakeAccountResolver{snapshot: accountSnapshot()}, &fakeAccountAccess{}, 0)

	out, err := adapter.Search(context.Background(), "u-1", aiapp.TraceSearchQuery{
		AccountID: "acc-1", Service: "payment", ErrorOnly: true, Minutes: 30, Limit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != aiapp.EvidenceStatusOK || len(out.Spans) != 1 {
		t.Fatalf("out = %+v", out)
	}
	span := out.Spans[0]
	if span.TraceID != "tr-1" || span.DurationMS != 800 || !span.Error {
		t.Fatalf("span = %+v", span)
	}
	// 白名单结构保证：TraceSearchSpan 类型上无 Attributes 字段（编译期边界）。
	if searcher.gotQ.ErrorOnly != true || searcher.gotQ.Service != "payment" {
		t.Fatalf("query passthrough: %+v", searcher.gotQ)
	}
	if searcher.gotQ.IncludeSpanAttributes {
		t.Fatal("IncludeSpanAttributes must stay false (IP boundary)")
	}
	if searcher.gotQ.To-searcher.gotQ.From != 30*60 {
		t.Fatalf("window = %d, want 1800", searcher.gotQ.To-searcher.gotQ.From)
	}
	if out.EvidenceID != "ev-t1" {
		t.Fatalf("evidence passthrough: %+v", out)
	}
}

func TestTraceSearchScopeDenied(t *testing.T) {
	searcher := &fakeTracesSearcher{result: &obsapp.TraceQueryResult{}}
	adapter := NewTraceSearchAdapter(searcher,
		&fakeAccountResolver{snapshot: accountSnapshot()},
		&fakeAccountAccess{err: apperr.New(apperr.CodePermissionDenied, "denied")}, 0)
	out, err := adapter.Search(context.Background(), "u-1", aiapp.TraceSearchQuery{AccountID: "acc-1"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != aiapp.EvidenceStatusPermissionDenied {
		t.Fatalf("scope denied: %+v", out)
	}
	// 无账号 skipped。
	out, _ = adapter.Search(context.Background(), "u-1", aiapp.TraceSearchQuery{})
	if out.Status != aiapp.EvidenceStatusSkipped || out.Reason != "no_account" {
		t.Fatalf("no account: %+v", out)
	}
	// provider 错误降级（授权放行的独立适配器）。
	searcher.err = errors.New("signoz down")
	passAdapter := NewTraceSearchAdapter(searcher,
		&fakeAccountResolver{snapshot: accountSnapshot()}, &fakeAccountAccess{}, 0)
	out, _ = passAdapter.Search(context.Background(), "u-1", aiapp.TraceSearchQuery{AccountID: "acc-1"})
	if out.Status != aiapp.EvidenceStatusError {
		t.Fatalf("error mapping: %+v", out)
	}
}

func TestTopologyGetOKCapsAndWhitelist(t *testing.T) {
	nodes := make([]obsdomain.TopologyNode, 0, 60)
	for i := 0; i < 60; i++ {
		nodes = append(nodes, obsdomain.TopologyNode{
			NodeID: "n", Name: "svc", Type: "service",
			Labels: map[string]string{"internal": "x"}, // labels 不得泄露
		})
	}
	querier := &fakeTopologyQuerier{result: &obsapp.TopologyQueryResult{
		EvidenceID: "ev-topo",
		Topology:   obsdomain.TopologySnapshot{Nodes: nodes, Edges: []obsdomain.TopologyEdge{{From: "a", To: "b", CallCount: 5}}},
	}}
	adapter := NewTopologyGetAdapter(querier, &fakeAccountResolver{snapshot: accountSnapshot()}, &fakeAccountAccess{}, 0)

	out, err := adapter.Get(context.Background(), "u-1", aiapp.TopologyGetQuery{AccountID: "acc-1", Minutes: 60})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != aiapp.EvidenceStatusOK {
		t.Fatalf("out = %+v", out)
	}
	// 节点数硬顶 50 + truncated 标注。
	if len(out.Nodes) != 50 || !out.Truncated {
		t.Fatalf("node cap: %d nodes truncated=%v", len(out.Nodes), out.Truncated)
	}
	// 边不受节点截断影响。
	if len(out.Edges) != 1 || out.Edges[0].CallCount != 5 {
		t.Fatalf("edges = %+v", out.Edges)
	}
	if querier.gotQ.ApplicationID != "" {
		t.Fatalf("application passthrough: %+v", querier.gotQ)
	}
}

func TestTopologyGetNoAccount(t *testing.T) {
	adapter := NewTopologyGetAdapter(&fakeTopologyQuerier{}, &fakeAccountResolver{}, &fakeAccountAccess{}, 0)
	out, _ := adapter.Get(context.Background(), "u-1", aiapp.TopologyGetQuery{})
	if out.Status != aiapp.EvidenceStatusSkipped || out.Reason != "no_account" {
		t.Fatalf("no account: %+v", out)
	}
	if _, err := NewTopologyGetAdapter(nil, nil, nil, 0).Get(context.Background(), "u-1", aiapp.TopologyGetQuery{AccountID: "x"}); err == nil {
		t.Fatal("nil querier must be unavailable error")
	}
}
