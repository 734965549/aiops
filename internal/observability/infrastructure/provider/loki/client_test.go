package loki

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/observability/domain"
)

func TestBuildLogQL(t *testing.T) {
	t.Run("service+keyword 组合", func(t *testing.T) {
		got := BuildLogQL(domain.LogQuery{Service: "payment-api", Keyword: "timeout"})
		want := `{service=~"payment-api"} |= ` + "`timeout`"
		if got != want {
			t.Fatalf("unexpected logql:\n got %q\nwant %q", got, want)
		}
	})
	t.Run("空 service 宽选择器", func(t *testing.T) {
		got := BuildLogQL(domain.LogQuery{Keyword: "err"})
		if !strings.HasPrefix(got, `{job=~".+"}`) {
			t.Fatalf("empty service must use wide selector, got %q", got)
		}
	})
	t.Run("trace_id 与 resource 行过滤", func(t *testing.T) {
		got := BuildLogQL(domain.LogQuery{Service: "svc", TraceID: "abc123", ResourceID: "res-9"})
		if !strings.Contains(got, "`abc123`") || !strings.Contains(got, "`res-9`") {
			t.Fatalf("trace/resource must become line filters, got %q", got)
		}
	})
	t.Run("注入防护：反引号剥离与正则转义", func(t *testing.T) {
		got := BuildLogQL(domain.LogQuery{Service: "svc.*", Keyword: "x`{malicious"})
		if strings.Contains(got, "svc.*\"") {
			t.Fatal("regex metachars must be escaped")
		}
		if strings.Contains(got, "x`") {
			t.Fatal("backtick must be stripped from raw string content")
		}
	})
}

func TestClientSearchLogs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/loki/api/v1/query_range" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer tk-1" {
			t.Errorf("bearer token missing")
		}
		if r.Header.Get("X-Scope-OrgID") != "tenant-a" {
			t.Errorf("org id header missing")
		}
		q := r.URL.Query()
		if q.Get("direction") != "backward" {
			t.Errorf("direction must be backward, got %q", q.Get("direction"))
		}
		if !strings.Contains(q.Get("query"), "service=~") {
			t.Errorf("query param must carry logql, got %q", q.Get("query"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"resultType": "streams",
				"result": []map[string]any{
					{
						"stream": map[string]string{"service": "payment-api", "level": "error", "job": "prod"},
						"values": [][2]string{
							{"1733788800123456789", "db timeout trace_id=abc123def4567890abcd more"},
							{"1733788799123456789", "connection refused"},
						},
					},
				},
			},
		})
	}))
	defer server.Close()

	client := NewClient()
	entries, err := client.SearchLogs(context.Background(), Endpoint{
		BaseURL: server.URL, Token: "tk-1", OrgID: "tenant-a",
	}, domain.LogQuery{Service: "payment-api", From: 1733788000, To: 1733788900, Limit: 10})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
	first := entries[0]
	if first.Service != "payment-api" || first.Level != "error" {
		t.Fatalf("service/level must come from stream labels, got %+v", first)
	}
	if first.Timestamp != 1733788800 {
		t.Fatalf("ns timestamp must convert to seconds, got %d", first.Timestamp)
	}
	if first.TraceID != "abc123def4567890abcd" {
		t.Fatalf("trace_id extraction failed, got %q", first.TraceID)
	}
	if first.Labels["job"] != "prod" {
		t.Fatalf("stream labels must be copied, got %v", first.Labels)
	}
}

func TestClientSearchLogsErrorPaths(t *testing.T) {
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
	t.Run("loki 业务错误透传", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "error", "error": "parse error at line 1"})
		}))
		defer server.Close()
		_, err := NewClient().SearchLogs(context.Background(), Endpoint{BaseURL: server.URL}, domain.LogQuery{Service: "x"})
		if err == nil || !strings.Contains(err.Error(), "parse error") {
			t.Fatalf("expected loki error passthrough, got %v", err)
		}
	})
	t.Run("basic auth 头发送", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u, p, ok := r.BasicAuth()
			if !ok || u != "reader" || p != "s3cret" {
				t.Errorf("basic auth missing or wrong: %v %q", ok, u)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "streams", "result": []any{}}})
		}))
		defer server.Close()
		_, err := NewClient().SearchLogs(context.Background(), Endpoint{
			BaseURL: server.URL, Username: "reader", Password: "s3cret",
		}, domain.LogQuery{Service: "x"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}
