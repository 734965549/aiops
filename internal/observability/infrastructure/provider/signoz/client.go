package signoz

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// Client 是 SigNoz query_range v3 只读查询客户端。
// 契约按 SigNoz v0.x POST /api/v3/query_range（builder 查询、list 面板）实现；
// 真实实例兼容性以现场验收为准（v0.85+ 的 v4/v5 API 适配留给后续切片）。
type Client struct {
	httpClient *http.Client
}

func NewClient() *Client {
	// 实测 1h 窗口查询 14-20s 且偶发抖动；15s 超时对真实查询偏紧。
	return &Client{httpClient: &http.Client{Timeout: 60 * time.Second}}
}

// Endpoint 是账号凭证材料解析出的连接信息；token 只在请求头内使用，禁止写日志。
type Endpoint struct {
	BaseURL string
	Token   string
}

// queryRangeRequest 是 v3 query_range 的最小请求结构：只覆盖平台日志/链路
// 搜索需要的 builder noop 列表查询，不实现聚合/公式等完整能力。
type queryRangeRequest struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
	Step  int64 `json:"step"`
	Req   struct {
		QueryType   string                      `json:"queryType"`
		PanelType   string                      `json:"panelType"`
		BuilderSpec map[string]builderQuerySpec `json:"builderQueries"`
	} `json:"compositeQuery"`
}

type builderQuerySpec struct {
	QueryName         string `json:"queryName"`
	DataSource        string `json:"dataSource"`
	AggregateOperator string `json:"aggregateOperator"`
	// AggregateAttribute / TimeAggregation 仅 metrics 数据源使用（time_series 面板）：
	// attribute 为 v3.AttributeKey 对象（与 filters 键同构，字符串形式会被拒）。
	AggregateAttribute *filterKey      `json:"aggregateAttribute,omitempty"`
	TimeAggregation    string          `json:"timeAggregation,omitempty"`
	Expression         string          `json:"expression"`
	Disabled           bool            `json:"disabled"`
	Limit              int             `json:"limit"`
	OrderBy            []orderByClause `json:"orderBy,omitempty"`
	SelectColumns      []selectColumn  `json:"selectColumns,omitempty"`
	Filters            *filterSet      `json:"filters,omitempty"`
	GroupBy            []filterKey     `json:"groupBy,omitempty"`
	StepInterval       int             `json:"stepInterval,omitempty"`
}

type orderByClause struct {
	ColumnName string `json:"columnName"`
	Order      string `json:"order"`
}

type selectColumn struct {
	// SigNoz v3 实测：selectColumns 元素字段名是 key；用 name 会被拒
	// ("select column is invalid key is empty")。内置列只需 key；
	// 属性列（批次 X5a）需完整 AttributeKey 形态（type=tag），否则服务端不返回该列。
	Key      string `json:"key"`
	DataType string `json:"dataType,omitempty"`
	Type     string `json:"type,omitempty"`
}

type filterSet struct {
	OP    string       `json:"op"`
	Items []filterItem `json:"items"`
}

// filterKey 是 v3.AttributeKey 实测结构：filters.items[].key 必须是对象，
// 字符串形式会被拒绝（cannot unmarshal string into v3.AttributeKey）。
// type 取值按实测：resource=资源属性（service.name），span=span/日志列，tag=通用属性。
type filterKey struct {
	Key      string `json:"key"`
	DataType string `json:"dataType"`
	Type     string `json:"type"`
}

type filterItem struct {
	Key      filterKey `json:"key"`
	Value    any       `json:"value"`
	Operator string    `json:"op"`
}

// querySeriesPoint 是聚合 series 的单个数据点；timestamp 可能是 epoch 毫秒数字或
// RFC3339 字符串，统一宽容解析（与 list item 同一口径）。
type querySeriesPoint struct {
	Timestamp any `json:"timestamp"`
	Value     any `json:"value"`
}

// querySeries 是聚合查询（groupBy）的分组序列：labels 携带分组键值。
// 数据点字段名按 SigNoz 版本/构建不同有两种实测形态：开源 v0.x 为 points，
// 部分 EE 构建（如 feature-iam-e2d0a20，203 实测）为 values——两者结构相同，
// 解析时合并宽容接受（批次 L11，203 discover-inventory 扫描实测计数恒 0 的根因）。
type querySeries struct {
	Labels      map[string]string   `json:"labels"`
	LabelsArray []map[string]string `json:"labelsArray"`
	Points      []querySeriesPoint  `json:"points"`
	Values      []querySeriesPoint  `json:"values"`
}

// dataPoints 返回序列的数据点——points 与 values 二选一存在，不会同时填充；
// 极端情况下若两者皆有，points 优先（开源 v3 权威定义）。
func (s querySeries) dataPoints() []querySeriesPoint {
	if len(s.Points) > 0 {
		return s.Points
	}
	return s.Values
}

// queryRangeResponse 按 SigNoz v3 实测结构解析：data.result[].list[]，
// 每个 item 为 {timestamp, data}；timestamp 在 item 级（不在 data 内），
// 可能是 epoch 毫秒数字或 RFC3339 字符串，统一宽容解析。
// series 用于聚合查询（groupBy）：labels 携带分组键值，points/values 携带计数。
type queryRangeResponse struct {
	Status string `json:"status"`
	Data   struct {
		Results []struct {
			QueryName string `json:"queryName"`
			List      []struct {
				Timestamp any            `json:"timestamp"`
				Data      map[string]any `json:"data"`
			} `json:"list"`
			Series []querySeries `json:"series"`
		} `json:"result"`
	} `json:"data"`
}

func (c *Client) doQueryRange(ctx context.Context, ep Endpoint, req queryRangeRequest) (*queryRangeResponse, error) {
	if c == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "signoz client is not configured")
	}
	base := strings.TrimRight(strings.TrimSpace(ep.BaseURL), "/")
	if base == "" {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "signoz base_url is not configured")
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "encode signoz query_range request failed")
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/v3/query_range", bytes.NewReader(raw))
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "build signoz request failed")
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if token := strings.TrimSpace(ep.Token); token != "" {
		// SigNoz API token 通过 SIGNOZ-API-KEY 请求头传递（v0.x 官方口径）。
		httpReq.Header.Set("SIGNOZ-API-KEY", token)
	}
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeUnavailable, "signoz query_range request failed")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeUnavailable, "read signoz response failed")
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, apperr.New(apperr.CodePermissionDenied, "signoz api token rejected")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, apperr.New(apperr.CodeUnavailable, fmt.Sprintf("signoz query_range returned status %d", resp.StatusCode))
	}
	var out queryRangeResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeUnavailable, "decode signoz query_range response failed")
	}
	return &out, nil
}

// IsServerSideQueryRangeError 报告错误是否为 SigNoz query_range 服务端 5xx。
// 服务端资源限制（ClickHouse bytes/内存）在大窗口 groupBy 聚合上以 500 表现——
// 扫描器据此缩短窗口重试；4xx 属请求构造问题不在此列（缩短窗口无意义）。
func IsServerSideQueryRangeError(err error) bool {
	if err == nil {
		return false
	}
	if apperr.CodeOf(err) != apperr.CodeUnavailable {
		return false
	}
	return strings.Contains(err.Error(), "query_range returned status 5")
}

// traceDependencyAttributeKeys 是依赖证据扫描关注的 span 属性（批次 X5a；
// 步骤 14.2 补充 net.peer.name/net.peer.ip/peer.address 等旧地址字段回退）。
// 非穷举——db.namespace/messaging 等未来证据类型落地时再扩展。
var traceDependencyAttributeKeys = []string{
	"db.system", "server.address", "db.name", "server.port",
	"net.peer.name", "net.peer.ip", "net.peer.port", "peer.address",
}

// traceDBResourceAttributeKeys 是 DB span 扫描的 K8s 资源属性列（type=resource；
// 203 实测 100% 携带，用于同名工作负载跨命名空间/集群消歧）。
var traceDBResourceAttributeKeys = []string{
	"k8s.namespace.name", "k8s.cluster.name", "k8s.pod.name",
}

func newListQuery(fromMS, toMS int64, dataSource string, limit int, columns []string, filters *filterSet) queryRangeRequest {
	return newListQueryWithAttributes(fromMS, toMS, dataSource, limit, columns, nil, filters)
}

// newListQueryWithAttributes 在 string 内置列之外支持 tag 属性列——
// 属性列以完整 AttributeKey 序列化，内置列行为不变。
func newListQueryWithAttributes(fromMS, toMS int64, dataSource string, limit int, columns []string, attributeKeys []string, filters *filterSet) queryRangeRequest {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	cols := make([]selectColumn, 0, len(columns)+len(attributeKeys))
	for _, col := range columns {
		cols = append(cols, selectColumn{Key: col})
	}
	for _, key := range attributeKeys {
		cols = append(cols, selectColumn{Key: key, DataType: "string", Type: "tag"})
	}
	spec := builderQuerySpec{
		QueryName: "A", DataSource: dataSource, AggregateOperator: "noop", Expression: "A",
		Limit: limit, Filters: filters, SelectColumns: cols,
		OrderBy: []orderByClause{{ColumnName: "timestamp", Order: "desc"}},
	}
	req := queryRangeRequest{Start: fromMS, End: toMS, Step: 60}
	req.Req.QueryType = "builder"
	req.Req.PanelType = "list"
	req.Req.BuilderSpec = map[string]builderQuerySpec{"A": spec}
	return req
}

func andItems(items []filterItem) *filterSet {
	if len(items) == 0 {
		return nil
	}
	return &filterSet{OP: "AND", Items: items}
}

// SearchLogs 按平台 LogQuery 语义查询 SigNoz 日志：service/keyword/traceID 翻译为
// attribute/body contains 过滤，时间窗对齐 ms。
func (c *Client) SearchLogs(ctx context.Context, ep Endpoint, q domain.LogQuery) ([]domain.LogEntry, error) {
	// logs 数据模型的实测口径：service 是资源属性 service.name（无 serviceName 列），
	// trace id 列名是 snake_case trace_id；过滤键与数据模型对齐，错误键会被 SigNoz
	// 显式拒绝而不是静默失效，现场验收如有偏差按错误信息再校准。
	items := []filterItem{}
	if service := strings.TrimSpace(q.Service); service != "" {
		items = append(items, filterItem{Key: filterKey{Key: "service.name", DataType: "string", Type: "resource"}, Value: service, Operator: "="})
	}
	if keyword := strings.TrimSpace(q.Keyword); keyword != "" {
		items = append(items, filterItem{Key: filterKey{Key: "body", DataType: "string", Type: "tag"}, Value: keyword, Operator: "contains"})
	}
	if traceID := strings.TrimSpace(q.TraceID); traceID != "" {
		items = append(items, filterItem{Key: filterKey{Key: "trace_id", DataType: "string", Type: "span"}, Value: traceID, Operator: "="})
	}
	// 最低级别下推为 severity_text IN (...)：不同 SDK 的大小写拼写不一，枚举常见变体；
	// 过滤键与 trace_id 同为日志静态列。未经真实实例校准，调用方仍会本地再过滤兜底。
	if texts := domain.SeverityTextsAtLeast(q.MinSeverity); len(texts) > 0 {
		items = append(items, filterItem{Key: filterKey{Key: "severity_text", DataType: "string", Type: "span"}, Value: texts, Operator: "in"})
	}
	// 资源属性等值过滤（P1-4 工作负载锚定检索）：按键排序保证请求形态确定；
	// 键形态（resource 类型 string 属性）未经真实实例校准，与 service.name 过滤同一口径。
	for _, key := range sortedStringKeys(q.ResourceAttributes) {
		items = append(items, filterItem{Key: filterKey{Key: key, DataType: "string", Type: "resource"}, Value: q.ResourceAttributes[key], Operator: "="})
	}
	req := newListQuery(q.From*1000, q.To*1000, "logs", q.Limit,
		[]string{"body", "severity_text", "trace_id"}, andItems(items))
	resp, err := c.doQueryRange(ctx, ep, req)
	if err != nil {
		return nil, err
	}
	entries := []domain.LogEntry{}
	for _, result := range resp.Data.Results {
		for _, item := range result.List {
			entries = append(entries, mapLogRow(item.Data, itemTimestampSeconds(item.Timestamp)))
		}
	}
	return entries, nil
}

// QueryTraces 查询链路 span 列表；service/keyword（匹配 operationName）/traceID 过滤。
func (c *Client) QueryTraces(ctx context.Context, ep Endpoint, q domain.TraceQuery) ([]domain.TraceSpan, error) {
	items := []filterItem{}
	if service := strings.TrimSpace(q.Service); service != "" {
		items = append(items, filterItem{Key: filterKey{Key: "service.name", DataType: "string", Type: "resource"}, Value: service, Operator: "="})
	}
	if traceID := strings.TrimSpace(q.TraceID); traceID != "" {
		items = append(items, filterItem{Key: filterKey{Key: "traceID", DataType: "string", Type: "span"}, Value: traceID, Operator: "="})
	}
	if q.ErrorOnly {
		items = append(items, filterItem{Key: filterKey{Key: "hasError", DataType: "bool", Type: "span"}, Value: true, Operator: "="})
	}
	var attrKeys []string
	if q.IncludeSpanAttributes {
		attrKeys = traceDependencyAttributeKeys
	}
	for _, key := range sortedStringKeys(q.ResourceAttributes) {
		items = append(items, filterItem{Key: filterKey{Key: key, DataType: "string", Type: "resource"}, Value: q.ResourceAttributes[key], Operator: "="})
	}
	req := newListQueryWithAttributes(q.From*1000, q.To*1000, "traces", q.Limit,
		[]string{"traceID", "spanID", "parentSpanID", "serviceName", "operationName", "durationNano", "timestamp", "statusMessage", "hasError"},
		attrKeys, andItems(items))
	resp, err := c.doQueryRange(ctx, ep, req)
	if err != nil {
		return nil, err
	}
	spans := []domain.TraceSpan{}
	for _, result := range resp.Data.Results {
		for _, item := range result.List {
			spans = append(spans, mapTraceRow(item.Data, itemTimestampSeconds(item.Timestamp)))
		}
	}
	// error_only 服务端过滤之外本地再兜底（防 schema 差异静默失效）；
	// min_latency_ms 在客户端已解析 durationNano 的基础上本地过滤，
	// 数值型服务端过滤的 dataType 口径未实测前不臆造。
	out := spans[:0]
	for _, span := range spans {
		if q.ErrorOnly && !span.Error {
			continue
		}
		if q.MinLatencyMS > 0 && span.DurationMS < q.MinLatencyMS {
			continue
		}
		out = append(out, span)
	}
	return out, nil
}

// QueryDBTraces 执行数据库调用 span 的专用扫描查询（步骤 14.2 断点 3/4）：
// 服务端 db.system exists 过滤，避免先取最新 N 条再丢弃非 DB span；同时请求地址回退字段
// 与 k8s 资源属性列。server.address 只用于消费方内存命中解析，不落日志/证据摘要。
func (c *Client) QueryDBTraces(ctx context.Context, ep Endpoint, q domain.TraceQuery) ([]domain.TraceSpan, error) {
	items := []filterItem{{
		Key: filterKey{Key: "db.system", DataType: "string", Type: "tag"}, Value: true, Operator: "exists",
	}}
	if service := strings.TrimSpace(q.Service); service != "" {
		items = append(items, filterItem{Key: filterKey{Key: "serviceName", DataType: "string", Type: "tag"}, Value: service, Operator: "="})
	}
	if traceID := strings.TrimSpace(q.TraceID); traceID != "" {
		items = append(items, filterItem{Key: filterKey{Key: "traceID", DataType: "string", Type: "span"}, Value: traceID, Operator: "="})
	}
	for _, key := range sortedStringKeys(q.ResourceAttributes) {
		items = append(items, filterItem{Key: filterKey{Key: key, DataType: "string", Type: "resource"}, Value: q.ResourceAttributes[key], Operator: "="})
	}
	limit := q.Limit
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	builtin := []string{"traceID", "spanID", "parentSpanID", "serviceName", "operationName", "durationNano", "timestamp", "statusMessage", "hasError"}
	cols := make([]selectColumn, 0, len(builtin)+len(traceDependencyAttributeKeys)+len(traceDBResourceAttributeKeys))
	for _, key := range builtin {
		cols = append(cols, selectColumn{Key: key})
	}
	for _, key := range traceDependencyAttributeKeys {
		cols = append(cols, selectColumn{Key: key, DataType: "string", Type: "tag"})
	}
	for _, key := range traceDBResourceAttributeKeys {
		cols = append(cols, selectColumn{Key: key, DataType: "string", Type: "resource"})
	}
	spec := builderQuerySpec{
		QueryName: "A", DataSource: "traces", AggregateOperator: "noop", Expression: "A",
		Limit: limit, Filters: &filterSet{OP: "AND", Items: items}, SelectColumns: cols,
		OrderBy: []orderByClause{{ColumnName: "timestamp", Order: "desc"}},
	}
	req := queryRangeRequest{Start: q.From * 1000, End: q.To * 1000, Step: 60}
	req.Req.QueryType = "builder"
	req.Req.PanelType = "list"
	req.Req.BuilderSpec = map[string]builderQuerySpec{"A": spec}
	resp, err := c.doQueryRange(ctx, ep, req)
	if err != nil {
		return nil, err
	}
	spans := []domain.TraceSpan{}
	for _, result := range resp.Data.Results {
		for _, item := range result.List {
			spans = append(spans, mapTraceRow(item.Data, itemTimestampSeconds(item.Timestamp)))
		}
	}
	return spans, nil
}

// QueryTopology 从窗口内 span 采样派生服务调用拓扑（trace 派生，非独立拓扑 API）。
// 采样上限 1000 条（list 面板单查询上限），按时间倒序取最近 span；
// 截断导致的远端子图缺失在契约如实登记。application_id 与 SigNoz service 无映射，
// 不做范围过滤（契约登记）。未经真实实例实测校准。
func (c *Client) QueryTopology(ctx context.Context, ep Endpoint, q domain.TopologyQuery) (*domain.TopologySnapshot, error) {
	req := newListQuery(q.From*1000, q.To*1000, "traces", 1000,
		[]string{"traceID", "spanID", "parentSpanID", "serviceName", "durationNano", "hasError"}, nil)
	resp, err := c.doQueryRange(ctx, ep, req)
	if err != nil {
		return nil, err
	}
	spans := []topologySpan{}
	for _, result := range resp.Data.Results {
		for _, item := range result.List {
			data := item.Data
			spans = append(spans, topologySpan{
				TraceID:      stringField(data, "traceID", "trace_id"),
				SpanID:       stringField(data, "spanID", "span_id"),
				ParentSpanID: stringField(data, "parentSpanID", "parent_span_id"),
				Service:      stringField(data, "serviceName", "service_name"),
				DurationMS:   float64(numberField(data, "durationNano", "duration_nano")) / 1e6,
				Error:        boolField(data, "hasError", "has_error"),
			})
		}
	}
	return deriveTopology(spans), nil
}

func stringField(data map[string]any, keys ...string) string {
	for _, key := range keys {
		if v, ok := data[key]; ok {
			switch t := v.(type) {
			case string:
				return t
			case float64:
				return fmt.Sprintf("%v", t)
			case json.Number:
				return t.String()
			}
		}
	}
	return ""
}

// itemTimestampSeconds 宽容解析 item 级时间戳：epoch 秒/毫秒/纳秒数字或 RFC3339 字符串。
func itemTimestampSeconds(value any) int64 {
	switch v := value.(type) {
	case float64:
		return epochSecondsNumber(int64(v))
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return epochSecondsNumber(n)
		}
	case string:
		if ts, err := time.Parse(time.RFC3339Nano, v); err == nil {
			return ts.Unix()
		}
		var n int64
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil {
			return epochSecondsNumber(n)
		}
	}
	return 0
}

func epochSecondsNumber(n int64) int64 {
	switch {
	case n > 1e15: // 纳秒
		return n / 1e9
	case n > 1e12: // 毫秒
		return n / 1000
	default:
		return n
	}
}

// serviceNameFromLogData 实测日志 service 在 resources_string 资源属性内
// （嵌套 map 或扁平键两种形态都兜底），不在顶层 serviceName。
func serviceNameFromLogData(data map[string]any) string {
	if resources, ok := data["resources_string"].(map[string]any); ok {
		if v, ok := resources["service.name"].(string); ok && v != "" {
			return v
		}
	}
	for _, key := range []string{`resources_string["service.name"]`, "resources_string.service.name"} {
		if v, ok := data[key].(string); ok && v != "" {
			return v
		}
	}
	return stringField(data, "serviceName", "service_name")
}

func mapLogRow(data map[string]any, timestamp int64) domain.LogEntry {
	return domain.LogEntry{
		Timestamp: timestamp,
		Level:     strings.ToLower(stringField(data, "severity_text", "severityText")),
		Service:   serviceNameFromLogData(data),
		Message:   stringField(data, "body"),
		TraceID:   stringField(data, "trace_id", "traceID"),
	}
}

func boolField(data map[string]any, keys ...string) bool {
	for _, key := range keys {
		switch v := data[key].(type) {
		case bool:
			return v
		case string:
			if strings.EqualFold(v, "true") {
				return true
			}
		}
	}
	return false
}

func numberField(data map[string]any, keys ...string) int64 {
	for _, key := range keys {
		switch v := data[key].(type) {
		case float64:
			return int64(v)
		case json.Number:
			if n, err := v.Int64(); err == nil {
				return n
			}
		case string:
			var n int64
			if _, err := fmt.Sscanf(v, "%d", &n); err == nil {
				return n
			}
		}
	}
	return 0
}

func mapTraceRow(data map[string]any, timestamp int64) domain.TraceSpan {
	// 实测 hasError 是 bool、durationNano 是数字、timestamp 在 item 级。
	hasError := boolField(data, "hasError", "has_error")
	span := domain.TraceSpan{
		TraceID:      stringField(data, "traceID", "trace_id"),
		SpanID:       stringField(data, "spanID", "span_id"),
		ParentSpanID: stringField(data, "parentSpanID", "parent_span_id"),
		Service:      stringField(data, "serviceName", "service_name"),
		Operation:    stringField(data, "operationName", "name"),
		StartTime:    timestamp,
		DurationMS:   int(numberField(data, "durationNano", "duration_nano") / 1e6),
		Error:        hasError,
	}
	if hasError {
		span.Status = "error"
		span.ErrorSummary = stringField(data, "statusMessage", "status_message")
	} else {
		span.Status = "ok"
	}
	// 批次 X5a：提取依赖证据属性——只在查询请求了属性列时非空；
	// 响应缺列（schema 差异/老版本 SigNoz）宽容为空，不视为错误。
	// 步骤 14.2：同口径读取 k8s 资源属性（仅 QueryDBTraces 请求，普通 trace 查询恒缺列为空）。
	for _, key := range traceDependencyAttributeKeys {
		if v := stringField(data, key); v != "" {
			if span.Attributes == nil {
				span.Attributes = map[string]string{}
			}
			span.Attributes[key] = v
		}
	}
	for _, key := range traceDBResourceAttributeKeys {
		if v := stringField(data, key); v != "" {
			if span.Attributes == nil {
				span.Attributes = map[string]string{}
			}
			span.Attributes[key] = v
		}
	}
	return span
}

// ServiceCount 是窗口内一个有真实数据的服务名及其条目计数。
type ServiceCount struct {
	Name  string
	Count int
}

// ListServiceCounts 用 count 聚合 + groupBy 扫描窗口内有数据的服务名清单。
// dataSource 为 logs 时按资源属性 service.name 分组，traces 时按 serviceName 分组；
// SigNoz v3 聚合响应以 series 返回，labels 键名与数据源 schema 对齐做宽容解析。
func (c *Client) ListServiceCounts(ctx context.Context, ep Endpoint, dataSource string, from, to int64) ([]ServiceCount, error) {
	groupKey := filterKey{Key: "service.name", DataType: "string", Type: "resource"}
	if strings.EqualFold(strings.TrimSpace(dataSource), "traces") {
		groupKey = filterKey{Key: "serviceName", DataType: "string", Type: "tag"}
	}
	windowSeconds := int((to - from) / 1000)
	if windowSeconds < 60 {
		windowSeconds = 60
	}
	spec := builderQuerySpec{
		QueryName: "A", DataSource: dataSource, AggregateOperator: "count", Expression: "A",
		GroupBy: []filterKey{groupKey}, StepInterval: windowSeconds, Limit: 1000,
	}
	req := queryRangeRequest{Start: from, End: to, Step: int64(windowSeconds)}
	req.Req.QueryType = "builder"
	req.Req.PanelType = "graph"
	req.Req.BuilderSpec = map[string]builderQuerySpec{"A": spec}
	resp, err := c.doQueryRange(ctx, ep, req)
	if err != nil {
		return nil, err
	}
	out := make([]ServiceCount, 0)
	for _, result := range resp.Data.Results {
		for _, series := range result.Series {
			name := seriesServiceName(series.Labels, series.LabelsArray)
			if name == "" {
				continue
			}
			count := 0
			for _, point := range series.dataPoints() {
				count += int(numberFieldValue(point.Value))
			}
			out = append(out, ServiceCount{Name: name, Count: count})
		}
	}
	return out, nil
}

func seriesServiceName(labels map[string]string, labelsArray []map[string]string) string {
	for _, key := range []string{"service.name", "serviceName", "service_name"} {
		if v := strings.TrimSpace(labels[key]); v != "" {
			return v
		}
	}
	for _, entry := range labelsArray {
		for _, key := range []string{"service.name", "serviceName", "service_name"} {
			if v := strings.TrimSpace(entry[key]); v != "" {
				return v
			}
		}
	}
	return ""
}

func numberFieldValue(value any) int64 {
	switch v := value.(type) {
	case float64:
		return int64(v)
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n
		}
	case string:
		var n int64
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil {
			return n
		}
		var f float64
		if _, err := fmt.Sscanf(v, "%g", &f); err == nil {
			return int64(f)
		}
	}
	return 0
}

// signozMetricAggregators 是平台 aggregator 到 SigNoz time/space aggregation 的最小诚实映射。
// 空 aggregator 默认 avg（time_series 面板必须有时间聚合，noop 对 metrics 无意义）；
// 其余值显式报错不臆造（rate 语义依赖指标类型知识，文档引导）。
var signozMetricAggregators = map[string]bool{"avg": true, "max": true, "min": true, "sum": true}

// QueryMetrics 按平台 MetricQuery 语义查询 SigNoz metrics（v3 builder time_series 面板）。
// 未经真实实例实测校准：请求形状按 SigNoz 开源仓库 pkg/query-service/model/v3 权威定义实现，
// 契约如实登记，现场验收如有偏差按错误信息再校准。
func (c *Client) QueryMetrics(ctx context.Context, ep Endpoint, q domain.MetricQuery) ([]domain.MetricSeries, error) {
	metric := strings.TrimSpace(q.Metric)
	if metric == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "metric is required")
	}
	agg := strings.ToLower(strings.TrimSpace(q.Aggregator))
	if agg == "" || agg == "raw" {
		agg = "avg"
	}
	if !signozMetricAggregators[agg] {
		return nil, apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("aggregator %q is not supported for signoz metrics; supported: avg/max/min/sum or empty (defaults to avg)", q.Aggregator))
	}
	items := []filterItem{}
	for k, v := range q.Dimensions {
		items = append(items, filterItem{Key: filterKey{Key: k, DataType: "string", Type: "tag"}, Value: v, Operator: "="})
	}
	// 键序稳定（map 遍历随机），保证证据哈希与测试确定性。
	sort.Slice(items, func(i, j int) bool { return items[i].Key.Key < items[j].Key.Key })
	step := q.Period
	if step <= 0 {
		step = 60
	}
	spec := builderQuerySpec{
		QueryName:          "A",
		DataSource:         "metrics",
		AggregateOperator:  agg,
		AggregateAttribute: &filterKey{Key: metric, DataType: "float64", Type: ""},
		TimeAggregation:    agg,
		Expression:         "A",
		Filters:            andItems(items),
		StepInterval:       step,
	}
	req := queryRangeRequest{Start: q.From * 1000, End: q.To * 1000, Step: int64(step)}
	req.Req.QueryType = "builder"
	req.Req.PanelType = "time_series"
	req.Req.BuilderSpec = map[string]builderQuerySpec{"A": spec}
	resp, err := c.doQueryRange(ctx, ep, req)
	if err != nil {
		return nil, err
	}
	series := []domain.MetricSeries{}
	for _, result := range resp.Data.Results {
		for _, s := range result.Series {
			points := make([]domain.MetricPoint, 0, len(s.dataPoints()))
			for _, pt := range s.dataPoints() {
				value, ok := seriesPointValue(pt.Value)
				if !ok {
					continue
				}
				points = append(points, domain.MetricPoint{TS: itemTimestampSeconds(pt.Timestamp), Value: value})
			}
			series = append(series, domain.MetricSeries{Metric: metric, Labels: s.Labels, Points: points})
		}
	}
	return series, nil
}

// seriesPointValue 宽容解析 series point value（float64 或数字字符串）。
func seriesPointValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case string:
		f, err := strconv.ParseFloat(n, 64)
		return f, err == nil
	}
	return 0, false
}

// sortedStringKeys 返回 map 键的排序副本，用于确定性构造过滤器顺序。
func sortedStringKeys(in map[string]string) []string {
	keys := make([]string, 0, len(in))
	for key := range in {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
