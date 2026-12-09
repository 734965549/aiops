package loki

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// Client 是 Loki HTTP API 只读客户端（/loki/api/v1/query_range）。
// 鉴权材料只进请求头；错误信息脱敏不回显查询串。
type Client struct {
	httpClient *http.Client
}

func NewClient() *Client {
	return &Client{httpClient: &http.Client{Timeout: 60 * time.Second}}
}

// lokiQueryRangeResponse 是 Loki query_range 响应的最小解码结构。
type lokiQueryRangeResponse struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Stream map[string]string `json:"stream"`
			Values [][2]string       `json:"values"`
		} `json:"result"`
	} `json:"data"`
	ErrorType string `json:"errorType"`
	Error     string `json:"error"`
}

// maxLogResponseBytes 限制单次响应体，防异常大结果拖垮进程（与 signoz 同量级）。
const maxLogResponseBytes = 8 << 20

// BuildLogQL 把统一 LogQuery 编译为 LogQL。
//
// 映射约定（批次 7c 决策，契约 §5.2 登记）：
//   - service 非空：流选择器 {service=~"<escaped>"}——用正则匹配兼容 service_name 归一差异；
//   - service 为空：{job=~".+"} 宽选择器（Loki 强制至少一个流匹配器）；
//   - keyword/trace_id：追加行过滤 |= 精确子串（比正则便宜且转义简单）；
//   - resource_id：追加行过滤——Loki 标签体系部署差异大，不做标签假设。
//
// 已知边界（契约登记）：宽选择器在大日志量 Loki 上开销高，部署方应通过
// service/keyword 收窄；标签体系（service/job/app 命名）不做自动探测。
func BuildLogQL(q domain.LogQuery) string {
	service := strings.TrimSpace(q.Service)
	var b strings.Builder
	if service != "" {
		b.WriteString(`{service=~"`)
		b.WriteString(escapeLogQLRegex(service))
		b.WriteString(`"}`)
	} else {
		b.WriteString(`{job=~".+"}`)
	}
	keyword := strings.TrimSpace(q.Keyword)
	if keyword != "" {
		b.WriteString(" |= `")
		b.WriteString(escapeLogQLRawString(keyword))
		b.WriteString("`")
	}
	traceID := strings.TrimSpace(q.TraceID)
	if traceID != "" {
		b.WriteString(" |= `")
		b.WriteString(escapeLogQLRawString(traceID))
		b.WriteString("`")
	}
	resourceID := strings.TrimSpace(q.ResourceID)
	if resourceID != "" {
		b.WriteString(" |= `")
		b.WriteString(escapeLogQLRawString(resourceID))
		b.WriteString("`")
	}
	return b.String()
}

// escapeLogQLRegex 转义正则元字符，把 service 输入约束为字面匹配。
func escapeLogQLRegex(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`\.+*?()|[]{}^$`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// escapeLogQLRawString 保证内容不破坏反引号原始字符串字面量。
// LogQL 原始字符串不能含反引号，输入含反引号时剥离（宁可少匹配不可注入语法）。
func escapeLogQLRawString(s string) string {
	return strings.ReplaceAll(s, "`", "")
}

// SearchLogs 执行 GET /loki/api/v1/query_range 并映射为统一 LogEntry。
// direction=backward 取最新优先；时间戳 ns epoch 字符串转秒。
func (c *Client) SearchLogs(ctx context.Context, ep Endpoint, q domain.LogQuery) ([]domain.LogEntry, error) {
	if c == nil || c.httpClient == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "loki client is not configured")
	}
	expr := BuildLogQL(q)
	u := strings.TrimRight(ep.BaseURL, "/") + "/loki/api/v1/query_range"
	params := url.Values{}
	params.Set("query", expr)
	if q.From > 0 {
		params.Set("start", strconv.FormatInt(q.From*1e9, 10))
	}
	if q.To > 0 {
		params.Set("end", strconv.FormatInt(q.To*1e9, 10))
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	params.Set("limit", strconv.Itoa(limit))
	params.Set("direction", "backward")

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u+"?"+params.Encode(), nil)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "build loki request failed")
	}
	if ep.Token != "" {
		req.Header.Set("Authorization", "Bearer "+ep.Token)
	}
	if ep.Username != "" {
		req.SetBasicAuth(ep.Username, ep.Password)
	}
	if ep.OrgID != "" {
		req.Header.Set("X-Scope-OrgID", ep.OrgID)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeUnavailable, "loki query request failed")
	}
	defer resp.Body.Close()
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxLogResponseBytes+1))
	if readErr != nil {
		return nil, apperr.Wrap(readErr, apperr.CodeUnavailable, "read loki response failed")
	}
	if len(data) > maxLogResponseBytes {
		return nil, apperr.New(apperr.CodeUnavailable, "loki response exceeds size limit")
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, apperr.New(apperr.CodePermissionDenied, "loki credential rejected")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, apperr.Newf(apperr.CodeUnavailable, "loki query returned status %d", resp.StatusCode)
	}
	var out lokiQueryRangeResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeUnavailable, "decode loki response failed")
	}
	if out.Status != "" && out.Status != "success" {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "loki query failed: "+sanitizeLokiError(out.Error))
	}
	return mapLokiEntries(out), nil
}

// mapLokiEntries 把流式结果摊平为 LogEntry：labels 取流标签，
// service 按 service/service_name/app/job 优先级提取，level 取 level/severity 标签。
func mapLokiEntries(out lokiQueryRangeResponse) []domain.LogEntry {
	total := 0
	for _, stream := range out.Data.Result {
		total += len(stream.Values)
	}
	entries := make([]domain.LogEntry, 0, total)
	for _, stream := range out.Data.Result {
		service := firstLabel(stream.Stream, "service", "service_name", "app", "job", "container")
		level := firstLabel(stream.Stream, "level", "severity", "log_level")
		for _, v := range stream.Values {
			ts := parseLokiTimestamp(v[0])
			entries = append(entries, domain.LogEntry{
				Timestamp: ts,
				Level:     level,
				Service:   service,
				Message:   v[1],
				TraceID:   extractTraceID(v[1]),
				Labels:    copyLabels(stream.Stream),
			})
		}
	}
	return entries
}

func firstLabel(labels map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(labels[k]); v != "" {
			return v
		}
	}
	return ""
}

func copyLabels(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// parseLokiTimestamp 解析 Loki ns epoch 字符串；失败回退 0（调用方按业务需要过滤）。
func parseLokiTimestamp(ns string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(ns), 10, 64)
	if err != nil {
		return 0
	}
	return n / 1e9
}

// extractTraceID 从日志行提取 trace_id（32 位 hex 或 trace_id=xxx 形态）。
// best-effort：日志格式无标准，提取不到留空，不做正则回扫整行的昂贵匹配。
func extractTraceID(line string) string {
	const marker = "trace_id="
	idx := strings.Index(line, marker)
	if idx < 0 {
		return ""
	}
	rest := line[idx+len(marker):]
	end := strings.IndexAny(rest, " \t,;]")
	if end < 0 {
		end = len(rest)
	}
	trace := strings.TrimSpace(rest[:end])
	if len(trace) >= 16 && len(trace) <= 64 {
		return trace
	}
	return ""
}

func sanitizeLokiError(msg string) string {
	const maxLen = 200
	msg = strings.TrimSpace(msg)
	if len(msg) > maxLen {
		return msg[:maxLen] + "..."
	}
	return msg
}
