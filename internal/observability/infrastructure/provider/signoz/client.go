package signoz

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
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
	return &Client{httpClient: &http.Client{Timeout: 15 * time.Second}}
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
		QueryType   string                     `json:"queryType"`
		PanelType   string                     `json:"panelType"`
		BuilderSpec map[string]builderQuerySpec `json:"builderQueries"`
	} `json:"compositeQuery"`
}

type builderQuerySpec struct {
	QueryName         string           `json:"queryName"`
	DataSource        string           `json:"dataSource"`
	AggregateOperator string           `json:"aggregateOperator"`
	Expression        string           `json:"expression"`
	Disabled          bool             `json:"disabled"`
	Limit             int              `json:"limit"`
	OrderBy           []orderByClause  `json:"orderBy,omitempty"`
	SelectColumns     []selectColumn   `json:"selectColumns,omitempty"`
	Filters           *filterSet       `json:"filters,omitempty"`
}

type orderByClause struct {
	ColumnName string `json:"columnName"`
	Order      string `json:"order"`
}

type selectColumn struct {
	Name string `json:"name"`
}

type filterSet struct {
	OP    string       `json:"op"`
	Items []filterItem `json:"items"`
}

type filterItem struct {
	Key      string `json:"key"`
	Value    any    `json:"value"`
	Operator string `json:"op"`
}

type queryRangeResponse struct {
	Status string `json:"status"`
	Data   struct {
		Results []struct {
			QueryName string `json:"queryName"`
			Rows      []struct {
				Data map[string]any `json:"data"`
			} `json:"rows"`
		} `json:"results"`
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

func newListQuery(fromMS, toMS int64, dataSource string, limit int, columns []string, filters *filterSet) queryRangeRequest {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	cols := make([]selectColumn, 0, len(columns))
	for _, col := range columns {
		cols = append(cols, selectColumn{Name: col})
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
	items := []filterItem{}
	if service := strings.TrimSpace(q.Service); service != "" {
		items = append(items, filterItem{Key: "serviceName", Value: service, Operator: "="})
	}
	if keyword := strings.TrimSpace(q.Keyword); keyword != "" {
		items = append(items, filterItem{Key: "body", Value: keyword, Operator: "contains"})
	}
	if traceID := strings.TrimSpace(q.TraceID); traceID != "" {
		items = append(items, filterItem{Key: "traceID", Value: traceID, Operator: "="})
	}
	req := newListQuery(q.From*1000, q.To*1000, "logs", q.Limit,
		[]string{"timestamp", "body", "severity_text", "serviceName", "traceID"}, andItems(items))
	resp, err := c.doQueryRange(ctx, ep, req)
	if err != nil {
		return nil, err
	}
	entries := []domain.LogEntry{}
	for _, result := range resp.Data.Results {
		for _, row := range result.Rows {
			entries = append(entries, mapLogRow(row.Data))
		}
	}
	return entries, nil
}

// QueryTraces 查询链路 span 列表；service/keyword（匹配 operationName）/traceID 过滤。
func (c *Client) QueryTraces(ctx context.Context, ep Endpoint, q domain.TraceQuery) ([]domain.TraceSpan, error) {
	items := []filterItem{}
	if service := strings.TrimSpace(q.Service); service != "" {
		items = append(items, filterItem{Key: "serviceName", Value: service, Operator: "="})
	}
	if traceID := strings.TrimSpace(q.TraceID); traceID != "" {
		items = append(items, filterItem{Key: "traceID", Value: traceID, Operator: "="})
	}
	req := newListQuery(q.From*1000, q.To*1000, "traces", q.Limit,
		[]string{"traceID", "spanID", "serviceName", "operationName", "durationNano", "timestamp", "statusMessage", "hasError"},
		andItems(items))
	resp, err := c.doQueryRange(ctx, ep, req)
	if err != nil {
		return nil, err
	}
	spans := []domain.TraceSpan{}
	for _, result := range resp.Data.Results {
		for _, row := range result.Rows {
			spans = append(spans, mapTraceRow(row.Data))
		}
	}
	return spans, nil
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

func epochSeconds(value string) int64 {
	if value == "" {
		return 0
	}
	if ts, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return ts.Unix()
	}
	var ms int64
	if _, err := fmt.Sscanf(value, "%d", &ms); err == nil && ms > 1e12 {
		return ms / 1000
	} else if ms > 0 {
		return ms
	}
	return 0
}

func mapLogRow(data map[string]any) domain.LogEntry {
	body := stringField(data, "body")
	return domain.LogEntry{
		Timestamp: epochSeconds(stringField(data, "timestamp")),
		Level:     strings.ToLower(stringField(data, "severity_text", "severityText")),
		Service:   stringField(data, "serviceName", "service_name"),
		Message:   body,
		TraceID:   stringField(data, "traceID", "trace_id"),
	}
}

func mapTraceRow(data map[string]any) domain.TraceSpan {
	durationNano := int64(0)
	if raw := stringField(data, "durationNano", "duration_nano"); raw != "" {
		_, _ = fmt.Sscanf(raw, "%d", &durationNano)
	}
	hasError := strings.EqualFold(stringField(data, "hasError", "has_error"), "true")
	statusMessage := stringField(data, "statusMessage", "status_message")
	span := domain.TraceSpan{
		TraceID:    stringField(data, "traceID", "trace_id"),
		SpanID:     stringField(data, "spanID", "span_id"),
		Service:    stringField(data, "serviceName", "service_name"),
		Operation:  stringField(data, "operationName", "name"),
		StartTime:  epochSeconds(stringField(data, "timestamp")),
		DurationMS: int(durationNano / 1e6),
		Error:      hasError,
	}
	if hasError {
		span.Status = "error"
		span.ErrorSummary = statusMessage
	} else {
		span.Status = "ok"
	}
	return span
}
