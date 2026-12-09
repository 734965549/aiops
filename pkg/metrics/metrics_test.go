package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestMiddlewareAndHandler RED 中间件按路由模板采集 + /metrics 端点可抓取。
func TestMiddlewareAndHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Middleware())
	r.GET("/api/items/:id", func(c *gin.Context) { c.Status(http.StatusOK) })
	r.GET("/metrics", gin.WrapH(Handler()))

	// 命中两次参数化路径（不同 id 应归并到同一模板标签）
	for _, id := range []string{"a-1", "a-2"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/items/"+id, nil)
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
	}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("metrics endpoint expected 200, got %d", w.Code)
	}
	body := w.Body.String()
	// 路由模板归并：不同 id 不得产生独立序列
	if !strings.Contains(body, `path="/api/items/:id"`) {
		t.Fatalf("expected route template label, body snippet: %s", body[:min(len(body), 400)])
	}
	if strings.Contains(body, "a-1") || strings.Contains(body, "a-2") {
		t.Fatal("raw path params must not appear in labels (cardinality explosion guard)")
	}
	if !strings.Contains(body, "aiops_http_requests_total") {
		t.Fatal("expected aiops_http_requests_total in exposition")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
