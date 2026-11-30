package signoz

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/observability/domain"
)

func TestClientSearchLogsBuildsV3Query(t *testing.T) {
	var capturedBody []byte
	var capturedToken string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedToken = r.Header.Get("SIGNOZ-API-KEY")
		capturedBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		// 实测真实结构：data.result[].list[]，item 级 timestamp，service 在 resources_string 嵌套 map。
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"queryName":"A","list":[
			{"timestamp":"2024-01-02T15:04:05Z","data":{"body":"connection refused","severity_text":"ERROR","resources_string":{"service.name":"order-api"},"trace_id":"abc123"}},
			{"timestamp":1704207845000,"data":{"body":"ok","severity_text":"INFO","resources_string":{"service.name":"order-api"}}}
		]}]}}`))
	}))
	defer server.Close()

	entries, err := NewClient().SearchLogs(context.Background(), Endpoint{BaseURL: server.URL, Token: "tok"}, domain.LogQuery{
		Service: "order-api", Keyword: "connection", TraceID: "abc123", From: 1704200000, To: 1704207860, Limit: 50,
	})
	if err != nil {
		t.Fatalf("search logs: %v", err)
	}
	if capturedToken != "tok" {
		t.Fatalf("api key header missing")
	}
	var req queryRangeRequest
	if err := json.Unmarshal(capturedBody, &req); err != nil {
		t.Fatalf("request is not valid json: %v", err)
	}
	if req.Start != 1704200000000 || req.End != 1704207860000 {
		t.Fatalf("window must be ms: %d-%d", req.Start, req.End)
	}
	spec := req.Req.BuilderSpec["A"]
	if spec.DataSource != "logs" || spec.AggregateOperator != "noop" || spec.Limit != 50 {
		t.Fatalf("builder spec wrong: %+v", spec)
	}
	if len(spec.Filters.Items) != 3 {
		t.Fatalf("service+keyword+traceID filters expected: %+v", spec.Filters)
	}
	want := []filterKey{
		{Key: "service.name", DataType: "string", Type: "resource"},
		{Key: "body", DataType: "string", Type: "tag"},
		{Key: "trace_id", DataType: "string", Type: "span"},
	}
	for i, item := range spec.Filters.Items {
		if item.Key != want[i] {
			t.Fatalf("filter %d key = %+v, want %+v", i, item.Key, want[i])
		}
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries: %+v", entries)
	}
	if entries[0].Level != "error" || entries[0].TraceID != "abc123" || entries[0].Service != "order-api" {
		t.Fatalf("row mapping wrong: %+v", entries[0])
	}
	if entries[0].Timestamp != 1704207845 {
		t.Fatalf("rfc3339 timestamp must convert to epoch seconds: %d", entries[0].Timestamp)
	}
	if entries[1].Timestamp != 1704207845 {
		t.Fatalf("ms numeric timestamp must convert: %d", entries[1].Timestamp)
	}
}

func TestClientQueryTracesMapsSpans(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"queryName":"A","list":[
			{"timestamp":"2024-01-02T15:04:05Z","data":{"traceID":"t1","spanID":"s1","serviceName":"order-api","operationName":"POST /orders","durationNano":250000000,"hasError":true,"statusMessage":"deadlock detected"}}
		]}]}}`))
	}))
	defer server.Close()

	spans, err := NewClient().QueryTraces(context.Background(), Endpoint{BaseURL: server.URL}, domain.TraceQuery{
		Service: "order-api", TraceID: "t1", From: 1704200000, To: 1704207860,
	})
	if err != nil {
		t.Fatalf("query traces: %v", err)
	}
	if len(spans) != 1 {
		t.Fatalf("expected 1 span: %+v", spans)
	}
	span := spans[0]
	if span.TraceID != "t1" || span.SpanID != "s1" || span.Operation != "POST /orders" {
		t.Fatalf("span mapping wrong: %+v", span)
	}
	if span.DurationMS != 250 {
		t.Fatalf("duration nano must convert to ms: %d", span.DurationMS)
	}
	if !span.Error || span.Status != "error" || span.ErrorSummary != "deadlock detected" {
		t.Fatalf("error mapping wrong: %+v", span)
	}
}

func TestClientAuthFailureMapped(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	_, err := NewClient().SearchLogs(context.Background(), Endpoint{BaseURL: server.URL, Token: "bad"}, domain.LogQuery{From: 1, To: 2})
	if err == nil || !strings.Contains(err.Error(), "token rejected") {
		t.Fatalf("auth failure must be explicit: %v", err)
	}
}

func TestClientRequiresBaseURL(t *testing.T) {
	_, err := NewClient().SearchLogs(context.Background(), Endpoint{}, domain.LogQuery{From: 1, To: 2})
	if err == nil || !strings.Contains(err.Error(), "base_url") {
		t.Fatalf("missing base_url must fail explicitly: %v", err)
	}
}

func TestClientQueryTracesErrorOnlyAndMinLatency(t *testing.T) {
	var capturedBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"queryName":"A","list":[
			{"timestamp":"2024-01-02T15:04:05Z","data":{"traceID":"t1","spanID":"s1","serviceName":"order-api","operationName":"POST /orders","durationNano":250000000,"hasError":true,"statusMessage":"deadlock detected"}},
			{"timestamp":"2024-01-02T15:04:06Z","data":{"traceID":"t1","spanID":"s2","serviceName":"order-api","operationName":"GET /health","durationNano":3000000,"hasError":false}}
		]}]}}`))
	}))
	defer server.Close()

	spans, err := NewClient().QueryTraces(context.Background(), Endpoint{BaseURL: server.URL}, domain.TraceQuery{
		ErrorOnly: true, MinLatencyMS: 100, From: 1704200000, To: 1704207860,
	})
	if err != nil {
		t.Fatalf("query traces: %v", err)
	}
	var req queryRangeRequest
	if err := json.Unmarshal(capturedBody, &req); err != nil {
		t.Fatalf("request is not valid json: %v", err)
	}
	spec := req.Req.BuilderSpec["A"]
	hasErrorFilter := false
	for _, item := range spec.Filters.Items {
		if item.Key.Key == "hasError" && item.Key.DataType == "bool" && item.Key.Type == "span" && item.Value == true {
			hasErrorFilter = true
		}
	}
	if !hasErrorFilter {
		t.Fatalf("error_only must translate to server-side hasError filter: %+v", spec.Filters.Items)
	}
	if len(spans) != 1 || spans[0].SpanID != "s1" {
		t.Fatalf("local filtering must drop ok/fast spans: %+v", spans)
	}
}
