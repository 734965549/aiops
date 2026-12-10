package elasticsearch

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// Client 是 Elasticsearch/OpenSearch 只读搜索客户端（POST /<index>/_search）。
// 鉴权材料只进请求头；错误信息脱敏不回显索引与查询体。
type Client struct {
	httpClient *http.Client
}

func NewClient() *Client {
	return &Client{httpClient: &http.Client{Timeout: 60 * time.Second}}
}

// maxSearchResponseBytes 限制单次响应体（与 loki 同量级）。
const maxSearchResponseBytes = 8 << 20

// buildESQuery 把统一 LogQuery 编译为 ES query DSL（批次 7d）。
//
// 映射约定（契约 §5.2.2 登记）：
//   - service 非空：multi_match 覆盖 service.name/service/job 三字段——ECS 部署差异
//     （点号 keyword 字段 vs text 类型）的折中，best_fields 任一命中即匹配；
//   - 时间窗：range @timestamp，epoch 秒转 epoch_millis；
//   - keyword/trace_id/resource_id：match_phrase on message——不解析查询操作符，
//     输入天然注入免疫（区别于 query_string）；假设 ECS message 字段存在；
//   - 全部为空：match_all 基础查询。
//
// 已知边界：非 ECS message 字段命名的部署搜索不到内容（返回空而非报错）；
// 深分页（search_after/scroll）v1 不支持，与 signoz/loki 单页语义一致。
func buildESQuery(q domain.LogQuery) map[string]any {
	must := make([]any, 0, 3)
	filter := make([]any, 0, 2)

	if service := strings.TrimSpace(q.Service); service != "" {
		filter = append(filter, map[string]any{
			"multi_match": map[string]any{
				"query":  service,
				"fields": []string{"service.name", "service", "job"},
				"type":   "best_fields",
			},
		})
	}
	if q.From > 0 || q.To > 0 {
		rangeSpec := map[string]any{"format": "epoch_millis"}
		if q.From > 0 {
			rangeSpec["gte"] = q.From * 1000
		}
		if q.To > 0 {
			rangeSpec["lte"] = q.To * 1000
		}
		filter = append(filter, map[string]any{"range": map[string]any{"@timestamp": rangeSpec}})
	}
	for _, text := range []string{q.Keyword, q.TraceID, q.ResourceID} {
		if v := strings.TrimSpace(text); v != "" {
			must = append(must, map[string]any{
				"match_phrase": map[string]any{"message": v},
			})
		}
	}

	var query map[string]any
	if len(must) == 0 && len(filter) == 0 {
		query = map[string]any{"match_all": map[string]any{}}
	} else {
		boolQuery := map[string]any{}
		if len(must) > 0 {
			boolQuery["must"] = must
		}
		if len(filter) > 0 {
			boolQuery["filter"] = filter
		}
		query = map[string]any{"bool": boolQuery}
	}

	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	return map[string]any{
		"size":             limit,
		"track_total_hits": false,
		"sort": []any{
			map[string]any{"@timestamp": map[string]any{"order": "desc"}},
		},
		"query": query,
	}
}

// esSearchResponse 是 _search 响应的最小解码结构；_source 保持 raw 以兼容 ECS 双形态。
type esSearchResponse struct {
	Hits struct {
		Hits []struct {
			Index  string          `json:"_index"`
			ID     string          `json:"_id"`
			Source json.RawMessage `json:"_source"`
		} `json:"hits"`
	} `json:"hits"`
	Error *struct {
		Type   string `json:"type"`
		Reason string `json:"reason"`
	} `json:"error"`
}

// SearchLogs 执行 POST /<index>/_search 并映射为统一 LogEntry。
func (c *Client) SearchLogs(ctx context.Context, ep Endpoint, q domain.LogQuery) ([]domain.LogEntry, error) {
	if c == nil || c.httpClient == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "elasticsearch client is not configured")
	}
	index := strings.TrimSpace(ep.Index)
	if index == "" {
		index = DefaultIndex
	}
	body, err := json.Marshal(buildESQuery(q))
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "build elasticsearch query failed")
	}
	u := strings.TrimRight(ep.BaseURL, "/") + "/" + index + "/_search"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "build elasticsearch request failed")
	}
	req.Header.Set("Content-Type", "application/json")
	// 鉴权头优先级：ApiKey（原生）> Bearer（代理/托管）> basic（ak_sk 语义）。
	switch {
	case ep.APIKey != "":
		req.Header.Set("Authorization", "ApiKey "+ep.APIKey)
	case ep.Token != "":
		req.Header.Set("Authorization", "Bearer "+ep.Token)
	case ep.Username != "":
		req.SetBasicAuth(ep.Username, ep.Password)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeUnavailable, "elasticsearch search request failed")
	}
	defer resp.Body.Close()
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxSearchResponseBytes+1))
	if readErr != nil {
		return nil, apperr.Wrap(readErr, apperr.CodeUnavailable, "read elasticsearch response failed")
	}
	if len(data) > maxSearchResponseBytes {
		return nil, apperr.New(apperr.CodeUnavailable, "elasticsearch response exceeds size limit")
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, apperr.New(apperr.CodePermissionDenied, "elasticsearch credential rejected")
	}
	var out esSearchResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeUnavailable, "decode elasticsearch response failed")
	}
	if out.Error != nil {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "elasticsearch query failed: "+sanitizeESError(out.Error.Reason))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, apperr.Newf(apperr.CodeUnavailable, "elasticsearch search returned status %d", resp.StatusCode)
	}
	return mapESHits(out), nil
}

// mapESHits 把 hits 映射为 LogEntry；ECS 字段兼容点号键与嵌套对象两形态。
func mapESHits(out esSearchResponse) []domain.LogEntry {
	entries := make([]domain.LogEntry, 0, len(out.Hits.Hits))
	for _, hit := range out.Hits.Hits {
		var source map[string]any
		if err := json.Unmarshal(hit.Source, &source); err != nil {
			continue // 单条文档损坏不中断整批
		}
		entries = append(entries, domain.LogEntry{
			Timestamp: parseESTimestamp(ecsField(source, "@timestamp", "timestamp")),
			Level:     ecsField(source, "log.level", "level"),
			Service:   ecsField(source, "service.name", "service", "job"),
			Message:   ecsField(source, "message", "msg", "log"),
			TraceID:   ecsField(source, "trace.id", "trace_id"),
			Labels:    flattenESLabels(source),
			Ref:       hit.Index + "/" + hit.ID,
		})
	}
	return entries
}

// ecsField 按优先级提取字段值，兼容两种 ECS 序列化形态：
// 点号键（"log.level"）与嵌套对象（{"log":{"level":...}}）。
func ecsField(source map[string]any, keys ...string) string {
	for _, key := range keys {
		if v := lookupDotted(source, key); v != "" {
			return v
		}
	}
	return ""
}

// lookupDotted 先查点号字面键，未命中再按路径下钻嵌套对象。
func lookupDotted(source map[string]any, dottedKey string) string {
	if raw, ok := source[dottedKey]; ok {
		if s, ok := raw.(string); ok {
			return strings.TrimSpace(s)
		}
	}
	parts := strings.Split(dottedKey, ".")
	var node any = source
	for _, part := range parts {
		m, ok := node.(map[string]any)
		if !ok {
			return ""
		}
		node = m[part]
		if node == nil {
			return ""
		}
	}
	if s, ok := node.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

// flattenESLabels 把 _source 的顶层标量键值对压平为 labels（嵌套对象跳过），
// 供下游展示但不保证完整——完整字段以 Ref 索引回查。
func flattenESLabels(source map[string]any) map[string]string {
	out := make(map[string]string, len(source))
	for k, v := range source {
		switch val := v.(type) {
		case string:
			out[k] = val
		case float64, bool:
			raw, err := json.Marshal(val)
			if err == nil {
				out[k] = string(raw)
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// parseESTimestamp 解析 ISO8601/RFC3339 时间戳为 epoch 秒；失败回退 0。
func parseESTimestamp(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.000Z0700"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.Unix()
		}
	}
	return 0
}

func sanitizeESError(msg string) string {
	const maxLen = 200
	msg = strings.TrimSpace(msg)
	if len(msg) > maxLen {
		return msg[:maxLen] + "..."
	}
	return msg
}
