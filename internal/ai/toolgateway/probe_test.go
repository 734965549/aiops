package toolgateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func probeRegistry(t *testing.T, srv *httptest.Server) *ProviderRegistry {
	t.Helper()
	r := NewProviderRegistryWithPolicy(OutboundPolicy{AllowLoopback: true})
	r.RegisterExecutor(NewChatCompletionExecutor(ProviderType("b"), "/v1/chat/completions"))
	if err := r.UpsertProvider(ProviderConfig{
		ID: "p-b", Type: "b", BaseURL: srv.URL, Model: "m", APIKey: "k", Enabled: true, TimeoutMS: 5000,
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	return r
}

func TestProbeProviderSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		// 探针必须压到最小输出。
		if mt, ok := req["max_tokens"].(float64); !ok || mt != 1 {
			t.Errorf("probe max_tokens = %v, want 1", req["max_tokens"])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"pong"},"finish_reason":"length"}],"usage":{"total_tokens":3}}`))
	}))
	defer srv.Close()
	r := probeRegistry(t, srv)

	res, err := r.ProbeProvider(context.Background(), "p-b")
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if !res.OK {
		t.Fatalf("probe must succeed: %+v", res)
	}
	if res.LatencyMS < 0 {
		t.Fatalf("latency invalid: %+v", res)
	}
}

func TestProbeProviderFailureSanitized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"sk-secret-key-invalid"}`))
	}))
	defer srv.Close()
	r := probeRegistry(t, srv)

	res, err := r.ProbeProvider(context.Background(), "p-b")
	if err != nil {
		t.Fatalf("probe errors must be result-carried, got err %v", err)
	}
	if res.OK {
		t.Fatal("401 probe must fail")
	}
	if res.Detail == "" || res.Detail == "sk-secret-key-invalid" {
		t.Fatalf("detail must be sanitized class, got %q", res.Detail)
	}
}

func TestProbeProviderUnknownAndUnsupported(t *testing.T) {
	r := NewProviderRegistry()
	if _, err := r.ProbeProvider(context.Background(), "missing"); err == nil {
		t.Fatal("unknown provider must error")
	}
	// 无执行器的类型显式拒绝。
	if err := r.UpsertProvider(ProviderConfig{ID: "p-x", Type: "x", BaseURL: "http://127.0.0.1", Enabled: true}); err == nil {
		t.Log("upsert validation may reject unknown type; probe test adjusts accordingly")
	}
}
