package signoz

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/734965549/aiops/internal/observability/domain"
)

func TestDeriveTopologyBuildsEdgesAndStats(t *testing.T) {
	spans := []topologySpan{
		// trace t1：gateway(根) -> order-api -> user-svc，user-svc 出错。
		{TraceID: "t1", SpanID: "s1", Service: "gateway", DurationMS: 100},
		{TraceID: "t1", SpanID: "s2", ParentSpanID: "s1", Service: "order-api", DurationMS: 80},
		{TraceID: "t1", SpanID: "s3", ParentSpanID: "s2", Service: "user-svc", DurationMS: 50, Error: true},
		// trace t2：同链路正常 + order-api 内部子 span 不产生边。
		{TraceID: "t2", SpanID: "s1", Service: "gateway", DurationMS: 200},
		{TraceID: "t2", SpanID: "s2", ParentSpanID: "s1", Service: "order-api", DurationMS: 150},
		{TraceID: "t2", SpanID: "s3", ParentSpanID: "s2", Service: "order-api", DurationMS: 40},
		{TraceID: "t2", SpanID: "s4", ParentSpanID: "s2", Service: "user-svc", DurationMS: 30},
		// trace t3：父 span 不在采样内 -> 不产生边，但节点统计保留。
		{TraceID: "t3", SpanID: "s9", ParentSpanID: "missing", Service: "user-svc", DurationMS: 20, Error: true},
	}
	snapshot := deriveTopology(spans)
	if len(snapshot.Nodes) != 3 {
		t.Fatalf("expected 3 service nodes: %+v", snapshot.Nodes)
	}
	// 排序确定性：gateway < order-api < user-svc。
	if snapshot.Nodes[0].Name != "gateway" || snapshot.Nodes[1].Name != "order-api" || snapshot.Nodes[2].Name != "user-svc" {
		t.Fatalf("nodes must be sorted by name: %+v", snapshot.Nodes)
	}
	userSvc := snapshot.Nodes[2]
	// user-svc：3 span、2 错误 -> error_rate 2/3。
	if userSvc.ErrorRate < 0.66 || userSvc.ErrorRate > 0.67 {
		t.Fatalf("user-svc error rate wrong: %v", userSvc.ErrorRate)
	}
	if len(snapshot.Edges) != 2 {
		t.Fatalf("expected 2 edges (missing parent and same-service excluded): %+v", snapshot.Edges)
	}
	// 边排序确定性：gateway->order-api 在前。
	if snapshot.Edges[0].From != "gateway" || snapshot.Edges[0].To != "order-api" || snapshot.Edges[0].CallCount != 2 {
		t.Fatalf("gateway->order-api edge wrong: %+v", snapshot.Edges[0])
	}
	if snapshot.Edges[1].From != "order-api" || snapshot.Edges[1].To != "user-svc" || snapshot.Edges[1].CallCount != 2 {
		t.Fatalf("order-api->user-svc edge wrong: %+v", snapshot.Edges[1])
	}
	// order-api->user-svc：2 调用 1 错误。
	if snapshot.Edges[1].ErrorRate != 0.5 {
		t.Fatalf("edge error rate wrong: %v", snapshot.Edges[1].ErrorRate)
	}
	// gateway p95： durations 100/200，最近秩 ceil(0.95*2)=2 -> 200。
	if snapshot.Nodes[0].P95MS != 200 {
		t.Fatalf("gateway p95 wrong: %v", snapshot.Nodes[0].P95MS)
	}
}

func TestDeriveTopologyEmptyInput(t *testing.T) {
	snapshot := deriveTopology(nil)
	if snapshot == nil || len(snapshot.Nodes) != 0 || len(snapshot.Edges) != 0 {
		t.Fatalf("empty input must produce empty non-nil snapshot: %+v", snapshot)
	}
}

func TestPercentile95(t *testing.T) {
	values := make([]float64, 0, 100)
	for i := 1; i <= 100; i++ {
		values = append(values, float64(i))
	}
	if got := percentile95(values); got != 95 {
		t.Fatalf("p95 of 1..100 must be 95: %v", got)
	}
	if got := percentile95(nil); got != 0 {
		t.Fatalf("empty input must be 0: %v", got)
	}
}

func TestClientQueryTopologyDerivesFromSpans(t *testing.T) {
	var capturedBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"queryName":"A","list":[
			{"timestamp":1704207845000,"data":{"traceID":"t1","spanID":"s1","parentSpanID":"","serviceName":"gateway","durationNano":100000000,"hasError":false}},
			{"timestamp":1704207845000,"data":{"traceID":"t1","spanID":"s2","parentSpanID":"s1","serviceName":"order-api","durationNano":80000000,"hasError":true}}
		]}]}}`))
	}))
	defer server.Close()

	snapshot, err := NewClient().QueryTopology(context.Background(), Endpoint{BaseURL: server.URL}, domain.TopologyQuery{
		From: 1704200000, To: 1704207860,
	})
	if err != nil {
		t.Fatalf("query topology: %v", err)
	}
	var req queryRangeRequest
	if err := json.Unmarshal(capturedBody, &req); err != nil {
		t.Fatalf("request is not valid json: %v", err)
	}
	spec := req.Req.BuilderSpec["A"]
	if spec.DataSource != "traces" || spec.Limit != 1000 {
		t.Fatalf("topology must sample traces list at limit 1000: %+v", spec)
	}
	foundParentCol := false
	for _, col := range spec.SelectColumns {
		if col.Key == "parentSpanID" {
			foundParentCol = true
		}
	}
	if !foundParentCol {
		t.Fatalf("select columns must include parentSpanID: %+v", spec.SelectColumns)
	}
	if len(snapshot.Nodes) != 2 || len(snapshot.Edges) != 1 {
		t.Fatalf("derived snapshot wrong: %+v", snapshot)
	}
	edge := snapshot.Edges[0]
	if edge.From != "gateway" || edge.To != "order-api" || edge.CallCount != 1 || edge.ErrorRate != 1 {
		t.Fatalf("edge wrong: %+v", edge)
	}
}
