package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func newRateLimitEngine(t *testing.T, cfg GatewayRateLimitConfig) (*miniredis.Miniredis, *gin.Engine) {
	t.Helper()
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("miniredis: %v", err)
	}
	t.Cleanup(mr.Close)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	gin.SetMode(gin.TestMode)
	r := gin.New()
	if rl := GatewayRateLimit(cfg, client); rl != nil {
		r.Use(rl)
	}
	r.GET("/api/ping", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	return mr, r
}

func TestGatewayRateLimitAllowsUnderThreshold(t *testing.T) {
	_, r := newRateLimitEngine(t, GatewayRateLimitConfig{Enabled: true, RequestsPerWindow: 3, WindowS: 60})
	for i := 0; i < 3; i++ {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
		r.ServeHTTP(w, req)
		if w.Code != http.StatusNoContent {
			t.Fatalf("request %d should pass, got %d", i+1, w.Code)
		}
	}
}

func TestGatewayRateLimitRejectsOverThreshold(t *testing.T) {
	_, r := newRateLimitEngine(t, GatewayRateLimitConfig{Enabled: true, RequestsPerWindow: 2, WindowS: 60})
	var last *httptest.ResponseRecorder
	for i := 0; i < 3; i++ {
		last = httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
		r.ServeHTTP(last, req)
	}
	if last.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", last.Code)
	}
	if last.Header().Get("Retry-After") != "60" {
		t.Fatalf("expected Retry-After 60, got %q", last.Header().Get("Retry-After"))
	}
	var resp struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(last.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Code != "RESOURCE_EXHAUSTED" {
		t.Fatalf("expected RESOURCE_EXHAUSTED, got %q body=%s", resp.Code, last.Body.String())
	}
}

func TestGatewayRateLimitDisabledReturnsNil(t *testing.T) {
	if got := GatewayRateLimit(GatewayRateLimitConfig{Enabled: false}, nil); got != nil {
		t.Fatal("disabled config should yield nil middleware")
	}
	if got := GatewayRateLimit(GatewayRateLimitConfig{Enabled: true}, nil); got != nil {
		t.Fatal("nil redis client should yield nil middleware")
	}
}

func TestGatewayRateLimitFailOpenOnRedisError(t *testing.T) {
	mr, r := newRateLimitEngine(t, GatewayRateLimitConfig{Enabled: true, RequestsPerWindow: 1, WindowS: 60})
	mr.Close() // 切断存储：限流故障不得阻断业务面
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("redis outage must fail-open, got %d", w.Code)
	}
}

func TestGatewayRateLimitWindowExpiry(t *testing.T) {
	mr, r := newRateLimitEngine(t, GatewayRateLimitConfig{Enabled: true, RequestsPerWindow: 1, WindowS: 60})
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
		r.ServeHTTP(w, req)
		if i == 0 && w.Code != http.StatusNoContent {
			t.Fatalf("first request should pass, got %d", w.Code)
		}
		if i == 1 && w.Code != http.StatusTooManyRequests {
			t.Fatalf("second request should be limited, got %d", w.Code)
		}
	}
	// 窗口过期后计数重置
	mr.FastForward(61 * time.Second)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("after window expiry counter resets, got %d", w.Code)
	}
}
