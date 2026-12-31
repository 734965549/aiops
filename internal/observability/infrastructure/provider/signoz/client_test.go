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

func TestClientQueryMetricsBuildsTimeSeriesQuery(t *testing.T) {
	var capturedBody []byte
	var capturedToken string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedToken = r.Header.Get("SIGNOZ-API-KEY")
		capturedBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"queryName":"A","series":[
			{"labels":{"host":"web-1"},"points":[{"timestamp":1704207600000,"value":12.5},{"timestamp":1704207660000,"value":"13.25"}]},
			{"labels":{"host":"web-2"},"points":[{"timestamp":1704207600000,"value":7.0}]}
		]}]}}`))
	}))
	defer server.Close()

	series, err := NewClient().QueryMetrics(context.Background(), Endpoint{BaseURL: server.URL, Token: "tok"}, domain.MetricQuery{
		Metric: "system_cpu_usage", Aggregator: "avg", Dimensions: map[string]string{"host": "web-1"}, Period: 60, From: 1704200000, To: 1704207860,
	})
	if err != nil {
		t.Fatalf("query metrics: %v", err)
	}
	if capturedToken != "tok" {
		t.Fatalf("api key header missing")
	}
	var req queryRangeRequest
	if err := json.Unmarshal(capturedBody, &req); err != nil {
		t.Fatalf("request is not valid json: %v", err)
	}
	if req.Req.PanelType != "time_series" {
		t.Fatalf("panel type must be time_series: %s", req.Req.PanelType)
	}
	spec := req.Req.BuilderSpec["A"]
	if spec.DataSource != "metrics" || spec.AggregateOperator != "avg" || spec.TimeAggregation != "avg" {
		t.Fatalf("builder spec wrong: %+v", spec)
	}
	if spec.AggregateAttribute == nil || spec.AggregateAttribute.Key != "system_cpu_usage" || spec.AggregateAttribute.DataType != "float64" {
		t.Fatalf("aggregate attribute wrong: %+v", spec.AggregateAttribute)
	}
	if spec.StepInterval != 60 || req.Step != 60 {
		t.Fatalf("step interval wrong: spec=%d req=%d", spec.StepInterval, req.Step)
	}
	if len(spec.Filters.Items) != 1 || spec.Filters.Items[0].Key.Key != "host" || spec.Filters.Items[0].Key.Type != "tag" {
		t.Fatalf("dimension filter wrong: %+v", spec.Filters)
	}
	if len(series) != 2 {
		t.Fatalf("expected 2 series: %+v", series)
	}
	if series[0].Labels["host"] != "web-1" || len(series[0].Points) != 2 {
		t.Fatalf("series mapping wrong: %+v", series[0])
	}
	if series[0].Points[0].TS != 1704207600 || series[0].Points[0].Value != 12.5 {
		t.Fatalf("point mapping wrong: %+v", series[0].Points[0])
	}
	if series[0].Points[1].Value != 13.25 {
		t.Fatalf("string numeric value must parse: %+v", series[0].Points[1])
	}
	if series[0].Metric != "system_cpu_usage" {
		t.Fatalf("metric name must be carried onto series: %s", series[0].Metric)
	}
}

func TestClientQueryMetricsDefaultsAndValidation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[]}}`))
	}))
	defer server.Close()

	// 空 aggregator 默认 avg。
	if _, err := NewClient().QueryMetrics(context.Background(), Endpoint{BaseURL: server.URL}, domain.MetricQuery{
		Metric: "m", From: 1, To: 2,
	}); err != nil {
		t.Fatalf("empty aggregator must default to avg: %v", err)
	}
	// 空 metric 拒绝。
	if _, err := NewClient().QueryMetrics(context.Background(), Endpoint{BaseURL: server.URL}, domain.MetricQuery{
		From: 1, To: 2,
	}); err == nil {
		t.Fatalf("empty metric must be rejected")
	}
	// 未知 aggregator 显式报错不臆造。
	if _, err := NewClient().QueryMetrics(context.Background(), Endpoint{BaseURL: server.URL}, domain.MetricQuery{
		Metric: "m", Aggregator: "rate", From: 1, To: 2,
	}); err == nil || !strings.Contains(err.Error(), "rate") {
		t.Fatalf("unknown aggregator must fail explicitly: %v", err)
	}
}

// 批次 X5a：属性列查询形状与属性提取钉住——未经真实实例实测校准（契约登记口径延续）。
func TestClientQueryTracesWithSpanAttributes(t *testing.T) {
	var capturedBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"queryName":"A","list":[
			{"timestamp":"2024-01-02T15:04:05Z","data":{"traceID":"t1","spanID":"s1","serviceName":"order-api","operationName":"SELECT","durationNano":5000000,"hasError":false,
				"db.system":"postgresql","server.address":"192.168.1.10","db.name":"orders","server.port":"5432"}}
		]}]}}`))
	}))
	defer server.Close()

	spans, err := NewClient().QueryTraces(context.Background(), Endpoint{BaseURL: server.URL}, domain.TraceQuery{
		From: 1704200000, To: 1704207860, IncludeSpanAttributes: true,
	})
	if err != nil {
		t.Fatalf("query traces: %v", err)
	}
	// 查询形状：4 个属性列以完整 AttributeKey（type=tag）出现。
	body := string(capturedBody)
	for _, key := range []string{"db.system", "server.address", "db.name", "server.port"} {
		if !strings.Contains(body, key) {
			t.Fatalf("attribute key %q must appear in query: %s", key, body)
		}
	}
	if !strings.Contains(body, `"type":"tag"`) {
		t.Fatalf("attribute columns must serialize as tag type: %s", body)
	}
	if len(spans) != 1 {
		t.Fatalf("expected 1 span: %+v", spans)
	}
	attrs := spans[0].Attributes
	if attrs["db.system"] != "postgresql" || attrs["server.address"] != "192.168.1.10" ||
		attrs["db.name"] != "orders" || attrs["server.port"] != "5432" {
		t.Fatalf("attribute mapping wrong: %+v", attrs)
	}
}

func TestClientQueryTracesWithoutAttributeFlagOmitsAttrColumns(t *testing.T) {
	var capturedBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[]}}`))
	}))
	defer server.Close()

	if _, err := NewClient().QueryTraces(context.Background(), Endpoint{BaseURL: server.URL}, domain.TraceQuery{
		From: 1704200000, To: 1704207860,
	}); err != nil {
		t.Fatalf("query traces: %v", err)
	}
	if strings.Contains(string(capturedBody), "server.address") {
		t.Fatal("attribute columns must not be selected without the flag")
	}
}

// 批次 L11：EE 构建（feature-iam-e2d0a20，203 实测）聚合 series 的数据点字段是
// values 而非开源 v0.x 的 points——两种形态都必须正确解析计数。
func TestClientListServiceCountsParsesValuesFormSeries(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"queryName":"A","series":[
			{"labels":{"service.name":"order-api"},"values":[{"timestamp":1704207845000,"value":17}]},
			{"labels":{"serviceName":"payment-svc"},"values":[{"timestamp":1704207845000,"value":"5"}]}
		]}]}}`))
	}))
	defer server.Close()

	counts, err := NewClient().ListServiceCounts(context.Background(), Endpoint{BaseURL: server.URL}, "traces", 1704200000000, 1704207860000)
	if err != nil {
		t.Fatalf("list service counts: %v", err)
	}
	if len(counts) != 2 {
		t.Fatalf("expected 2 service counts: %+v", counts)
	}
	if counts[0].Name != "order-api" || counts[0].Count != 17 {
		t.Fatalf("values form count must parse: %+v", counts[0])
	}
	if counts[1].Count != 5 {
		t.Fatalf("numeric string value must parse: %+v", counts[1])
	}
}

func TestClientListServiceCountsParsesPointsFormSeries(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"queryName":"A","series":[
			{"labels":{"service.name":"order-api"},"points":[{"timestamp":1704207845000,"value":42}]}
		]}]}}`))
	}))
	defer server.Close()

	counts, err := NewClient().ListServiceCounts(context.Background(), Endpoint{BaseURL: server.URL}, "logs", 1704200000000, 1704207860000)
	if err != nil {
		t.Fatalf("list service counts: %v", err)
	}
	if len(counts) != 1 || counts[0].Count != 42 {
		t.Fatalf("points form count must parse: %+v", counts)
	}
}

func TestIsServerSideQueryRangeError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"status":"error","errorType":"internal","message":"resource bytes limit exceeded"}`))
	}))
	defer server.Close()

	_, err := NewClient().ListServiceCounts(context.Background(), Endpoint{BaseURL: server.URL}, "logs", 1704200000000, 1704207860000)
	if err == nil {
		t.Fatalf("500 must surface as error")
	}
	if !IsServerSideQueryRangeError(err) {
		t.Fatalf("5xx must classify as server-side: %v", err)
	}
	if IsServerSideQueryRangeError(nil) {
		t.Fatalf("nil error must not classify")
	}
}

// 步骤 14.2：DB span 专用查询——服务端 db.system exists 过滤 + k8s 资源属性列（resource 类型）映射。
func TestClientQueryDBTracesSendsExistsFilterAndMapsK8sAttributes(t *testing.T) {
	var capturedBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedBody, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"queryName":"A","list":[
			{"timestamp":"2026-12-31T10:00:00Z","data":{"traceID":"t1","spanID":"s1","serviceName":"pv-upms","operationName":"SELECT","durationNano":5000000,"hasError":false,
				"db.system":"mysql","server.address":"10.0.0.1","db.name":"orders","k8s.namespace.name":"aurora-prod","k8s.cluster.name":"aurora-prod-cce-master"}}
		]}]}}`))
	}))
	defer server.Close()

	spans, err := NewClient().QueryDBTraces(context.Background(), Endpoint{BaseURL: server.URL}, domain.TraceQuery{
		From: 1704200000, To: 1704207860, Limit: 500,
	})
	if err != nil {
		t.Fatalf("query db traces: %v", err)
	}
	body := string(capturedBody)
	if !strings.Contains(body, `"key":"db.system"`) || !strings.Contains(body, `"op":"exists"`) {
		t.Fatalf("db.system exists filter missing: %s", body)
	}
	if !strings.Contains(body, `"key":"k8s.namespace.name"`) || !strings.Contains(body, `"type":"resource"`) {
		t.Fatalf("k8s resource attribute columns missing: %s", body)
	}
	if !strings.Contains(body, `"key":"net.peer.name"`) {
		t.Fatalf("net.peer.name fallback column missing: %s", body)
	}
	if len(spans) != 1 {
		t.Fatalf("expected 1 span: %+v", spans)
	}
	attrs := spans[0].Attributes
	if attrs["db.system"] != "mysql" || attrs["server.address"] != "10.0.0.1" ||
		attrs["k8s.namespace.name"] != "aurora-prod" || attrs["k8s.cluster.name"] != "aurora-prod-cce-master" {
		t.Fatalf("attribute mapping wrong: %+v", attrs)
	}
}
