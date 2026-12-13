package toolgateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/prometheus/client_golang/prometheus"
)

// chat_stream_metrics_test.go 批次 Z5 流式 AI 调用计量测试：
// success/failed/aborted 三态分类、按 HTTP 尝试粒度计数、终止帧 usage token 上报。
// 计数读取经 DefaultGatherer 文本聚合实现，避免引入 testutil 依赖链（保持 go.mod 稳定）。

func streamMetricCount(result string) float64 {
	return gatherCounterValue("aiops_ai_calls_total", "result", result)
}

func streamTokenCount(kind string) float64 {
	return gatherCounterValue("aiops_ai_tokens_total", "kind", kind)
}

// gatherCounterValue 从默认注册表读取带单标签的计数器当前值；不存在返回 0。
func gatherCounterValue(metricName, labelKey, labelValue string) float64 {
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		return 0
	}
	for _, family := range families {
		if family.GetName() != metricName {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == labelKey && label.GetValue() == labelValue {
					return metric.GetCounter().GetValue()
				}
			}
		}
	}
	return 0
}

func TestStreamMetricsSuccessWithUsageTokens(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`data: {"choices":[{"delta":{"content":"ok"}}]}`,
			`data: {"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"total_tokens":30,"prompt_tokens":20,"completion_tokens":10}}`,
			`data: [DONE]`,
		)
	}))
	defer srv.Close()

	before := streamMetricCount("success")
	promptBefore := streamTokenCount("prompt")
	completionBefore := streamTokenCount("completion")

	registry := chatTestRegistry(t, srv.URL)
	result, err := registry.CompleteStream(context.Background(), "ark", "sys", "user", func(string, string) error { return nil })
	if err != nil {
		t.Fatalf("complete stream: %v", err)
	}
	if result == nil || result.Content != "ok" {
		t.Fatalf("result = %+v", result)
	}
	if got := streamMetricCount("success") - before; got != 1 {
		t.Fatalf("success metric delta = %v, want 1", got)
	}
	if got := streamTokenCount("prompt") - promptBefore; got != 20 {
		t.Fatalf("prompt tokens delta = %v, want 20", got)
	}
	if got := streamTokenCount("completion") - completionBefore; got != 10 {
		t.Fatalf("completion tokens delta = %v, want 10", got)
	}
}

func TestStreamMetricsFailureCountedPerAttempt(t *testing.T) {
	withFastRetries(t)
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	failedBefore := streamMetricCount("failed")
	registry := chatTestRegistry(t, srv.URL)
	if _, err := registry.CompleteStream(context.Background(), "ark", "sys", "user", func(string, string) error { return nil }); err == nil {
		t.Fatal("expect error")
	}
	// 500 可重试：chatStreamMaxAttempts 次尝试各计一次 failed（与 doChatRequest 按 HTTP 尝试同口径）。
	if got := streamMetricCount("failed") - failedBefore; got != float64(chatStreamMaxAttempts) {
		t.Fatalf("failed metric delta = %v, want %d (per-attempt)", got, chatStreamMaxAttempts)
	}
}

func TestStreamMetricsClientAbortClassifiedNotFailed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w, `data: {"choices":[{"delta":{"content":"part"}}]}`)
		// 不再写入——emit 失败立即中断请求。
		time.Sleep(100 * time.Millisecond)
	}))
	defer srv.Close()

	abortedBefore := streamMetricCount("aborted")
	failedBefore := streamMetricCount("failed")
	registry := chatTestRegistry(t, srv.URL)
	emitErr := errors.New("client gone")
	_, err := registry.CompleteStream(context.Background(), "ark", "sys", "user", func(string, string) error {
		return emitErr
	})
	if err == nil {
		t.Fatal("expect emit error")
	}
	if apperr.CodeOf(err) != apperr.CodeAborted {
		t.Fatalf("code = %q, want ABORTED", apperr.CodeOf(err))
	}
	if got := streamMetricCount("aborted") - abortedBefore; got != 1 {
		t.Fatalf("aborted metric delta = %v, want 1", got)
	}
	if got := streamMetricCount("failed") - failedBefore; got != 0 {
		t.Fatalf("client abort must not pollute failed, delta = %v", got)
	}
}

func TestStreamMetricsParentCancelClassifiedAborted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 有限睡眠不响应——客户端 80ms 取消先于响应到达；
		// 不能用 <-r.Context().Done()：HTTP/1.1 服务端 handler 运行期间不主动读连接，
		// 感知不到客户端断开会导致 httptest Close 悬挂。
		time.Sleep(400 * time.Millisecond)
	}))
	defer srv.Close()

	abortedBefore := streamMetricCount("aborted")
	ctx, cancel := context.WithCancel(context.Background())
	registry := chatTestRegistry(t, srv.URL)
	go func() {
		time.Sleep(80 * time.Millisecond)
		cancel()
	}()
	if _, err := registry.CompleteStream(ctx, "ark", "sys", "user", func(string, string) error { return nil }); err == nil {
		t.Fatal("expect cancel error")
	}
	if got := streamMetricCount("aborted") - abortedBefore; got < 1 {
		t.Fatalf("parent cancel must classify aborted, delta = %v", got)
	}
}

func TestNativeStreamMetricsSuccessCounted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSSE(w,
			`data: {"choices":[{"delta":{"content":"{\"summary\":\"s\"}"}}]}`,
			`data: {"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"total_tokens":15,"prompt_tokens":9,"completion_tokens":6}}`,
			`data: [DONE]`,
		)
	}))
	defer srv.Close()

	before := streamMetricCount("success")
	registry := NewProviderRegistryWithPolicy(OutboundPolicy{AllowLoopback: true})
	registry.RegisterExecutor(NewChatCompletionExecutor(ProviderTypeB, "/chat/completions"))
	if err := registry.UpsertProvider(ProviderConfig{
		ID: "ark", Type: ProviderTypeB, BaseURL: srv.URL, Model: "ep-2024", APIKey: "secret", Enabled: true,
	}); err != nil {
		t.Fatalf("upsert provider: %v", err)
	}
	if _, err := registry.CompleteNativeStream(context.Background(), "ark",
		[]NativeMessage{{Role: "user", Content: "hi"}}, nil,
		func(string, string) error { return nil }); err != nil {
		t.Fatalf("native complete stream: %v", err)
	}
	if got := streamMetricCount("success") - before; got != 1 {
		t.Fatalf("native success metric delta = %v, want 1", got)
	}
}
