package elasticsearch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/observability/domain"
)

func TestBuildESQuery(t *testing.T) {
	t.Run("service+keyword+时间窗组合", func(t *testing.T) {
		q := buildESQuery(domain.LogQuery{Service: "payment-api", Keyword: "timeout", From: 1733788000, To: 1733788900, Limit: 50})
		if q["size"] != 50 {
			t.Fatalf("size must honor limit, got %v", q["size"])
		}
		query := q["query"].(map[string]any)["bool"].(map[string]any)
		filter := query["filter"].([]any)
		if len(filter) != 2 {
			t.Fatalf("expected service+range filters, got %d", len(filter))
		}
		mm := filter[0].(map[string]any)["multi_match"].(map[string]any)
		if mm["query"] != "payment-api" {
			t.Fatalf("service must enter multi_match, got %v", mm["query"])
		}
		must := query["must"].([]any)
		mp := must[0].(map[string]any)["match_phrase"].(map[string]any)
		if mp["message"] != "timeout" {
			t.Fatalf("keyword must become match_phrase on message, got %v", mp)
		}
	})
	t.Run("空条件 match_all", func(t *testing.T) {
		q := buildESQuery(domain.LogQuery{})
		if _, ok := q["query"].(map[string]any)["match_all"]; !ok {
			t.Fatalf("empty query must be match_all, got %v", q["query"])
		}
		if q["size"] != 100 {
			t.Fatalf("default limit must be 100, got %v", q["size"])
		}
	})
	t.Run("注入输入字面性：match_phrase 不解析操作符", func(t *testing.T) {
		malicious := `x" OR * AND (y)`
		q := buildESQuery(domain.LogQuery{Keyword: malicious})
		raw, _ := json.Marshal(q)
		escaped, _ := json.Marshal(malicious)
		if !strings.Contains(string(raw), string(escaped)) {
			t.Fatal("input must pass through literally as match_phrase value")
		}
		// 操作符只出现在值内部，不产生查询结构变化——结构上只有 bool/must/match_phrase
		if strings.Contains(string(raw), "query_string") {
			t.Fatal("query_string must never be used (operator injection surface)")
		}
	})
	t.Run("trace_id/resource_id 追加独立 match_phrase", func(t *testing.T) {
		q := buildESQuery(domain.LogQuery{Service: "svc", TraceID: "abc123", ResourceID: "res-9"})
		must := q["query"].(map[string]any)["bool"].(map[string]any)["must"].([]any)
		if len(must) != 2 {
			t.Fatalf("trace+resource must produce 2 match_phrase clauses, got %d", len(must))
		}
	})
}

func TestClientSearchLogs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/logs-app/_search") {
			t.Errorf("index must enter path, got %q", r.URL.Path)
		}
		if r.Method != http.MethodPost {
			t.Errorf("search must be POST, got %q", r.Method)
		}
		if r.Header.Get("Authorization") != "ApiKey api-key-1" {
			t.Errorf("api key header missing, got %q", r.Header.Get("Authorization"))
		}
		// 混合 ECS 形态：第一条点号键、第二条嵌套对象
		_ = json.NewEncoder(w).Encode(map[string]any{
			"hits": map[string]any{
				"hits": []map[string]any{
					{
						"_index": "logs-app-2026.12.10", "_id": "doc-1",
						"_source": map[string]any{
							"@timestamp":   "2026-12-10T08:30:00.000Z",
							"message":      "db timeout occurred",
							"log.level":    "error",
							"service.name": "payment-api",
							"trace.id":     "abc123def4567890abcd1234567890ab",
							"host":         "node-1",
						},
					},
					{
						"_index": "logs-app-2026.12.10", "_id": "doc-2",
						"_source": map[string]any{
							"@timestamp": "2026-12-10T08:29:00Z",
							"message":    "request completed",
							"log":        map[string]any{"level": "info"},
							"service":    map[string]any{"name": "order-api"},
						},
					},
				},
			},
		})
	}))
	defer server.Close()

	entries, err := NewClient().SearchLogs(context.Background(), Endpoint{
		BaseURL: server.URL, Index: "logs-app", APIKey: "api-key-1",
	}, domain.LogQuery{Service: "payment-api", From: 1733788000, To: 1733788900})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
	first := entries[0]
	if first.Service != "payment-api" || first.Level != "error" {
		t.Fatalf("dotted-key ECS shape must parse, got %+v", first)
	}
	if first.TraceID != "abc123def4567890abcd1234567890ab" {
		t.Fatalf("trace.id dotted key must parse, got %q", first.TraceID)
	}
	wantTs, err := time.Parse(time.RFC3339, "2026-12-10T08:30:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if first.Timestamp != wantTs.Unix() {
		t.Fatalf("iso timestamp must convert, got %d want %d", first.Timestamp, wantTs.Unix())
	}
	if first.Ref != "logs-app-2026.12.10/doc-1" {
		t.Fatalf("ref must carry index/id, got %q", first.Ref)
	}
	second := entries[1]
	if second.Service != "order-api" || second.Level != "info" {
		t.Fatalf("nested-object ECS shape must parse, got %+v", second)
	}
	if first.Labels["host"] != "node-1" {
		t.Fatalf("scalar source fields must flatten into labels, got %v", first.Labels)
	}
}

func TestClientSearchLogsAuthAndErrors(t *testing.T) {
	t.Run("Bearer 优先于 basic", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer tk" {
				t.Errorf("bearer must win over basic, got %q", r.Header.Get("Authorization"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"hits": map[string]any{"hits": []any{}}})
		}))
		defer server.Close()
		_, err := NewClient().SearchLogs(context.Background(), Endpoint{
			BaseURL: server.URL, Token: "tk", Username: "u", Password: "p",
		}, domain.LogQuery{Service: "x"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("默认索引 logs-*", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/logs-*/_search") && !strings.Contains(r.URL.Path, "logs-") {
				t.Errorf("default index must be logs-*, got %q", r.URL.Path)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"hits": map[string]any{"hits": []any{}}})
		}))
		defer server.Close()
		_, err := NewClient().SearchLogs(context.Background(), Endpoint{BaseURL: server.URL}, domain.LogQuery{Service: "x"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("401 映射 PermissionDenied", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer server.Close()
		_, err := NewClient().SearchLogs(context.Background(), Endpoint{BaseURL: server.URL}, domain.LogQuery{Service: "x"})
		if err == nil || !strings.Contains(err.Error(), "credential rejected") {
			t.Fatalf("expected credential rejection, got %v", err)
		}
	})
	t.Run("error.reason 透传", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{"type": "parsing_exception", "reason": "no such index [logs-x]"},
			})
		}))
		defer server.Close()
		_, err := NewClient().SearchLogs(context.Background(), Endpoint{BaseURL: server.URL}, domain.LogQuery{Service: "x"})
		if err == nil || !strings.Contains(err.Error(), "no such index") {
			t.Fatalf("expected error reason passthrough, got %v", err)
		}
	})
}
