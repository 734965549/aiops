package toolgateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
)

// nativeStreamServer 按行回放 SSE 流的测试服务器。
func nativeStreamServer(t *testing.T, lines []string, capture func(body []byte, accept string)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if capture != nil {
			body, _ := io.ReadAll(r.Body)
			capture(body, r.Header.Get("Accept"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for _, line := range lines {
			_, _ = io.WriteString(w, line+"\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
}

func TestParseNativeStreamLineToolCallFragments(t *testing.T) {
	delta, ok := parseNativeStreamLine([]byte(`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call-1","type":"function","function":{"name":"metrics.query","arguments":"{\"a\":"}}]}}]}`))
	if !ok {
		t.Fatal("tool call chunk must parse")
	}
	if len(delta.Fragments) != 1 {
		t.Fatalf("fragments: %+v", delta.Fragments)
	}
	fragment := delta.Fragments[0]
	if fragment.Index != 0 || fragment.ID != "call-1" || fragment.Name != "metrics.query" || fragment.Arguments != `{"a":` {
		t.Fatalf("fragment wrong: %+v", fragment)
	}
}

func TestParseNativeStreamLineContentAndDone(t *testing.T) {
	delta, ok := parseNativeStreamLine([]byte(`data: {"choices":[{"delta":{"content":"答","reasoning_content":"想"},"finish_reason":"stop"}],"usage":{"total_tokens":9}}`))
	if !ok || delta.Content != "答" || delta.Reasoning != "想" || delta.FinishReason != "stop" || delta.Usage != 9 {
		t.Fatalf("content delta wrong: %+v", delta)
	}
	done, ok := parseNativeStreamLine([]byte("data: [DONE]"))
	if !ok || !done.Done {
		t.Fatalf("done sentinel must parse: %+v", done)
	}
	if _, ok := parseNativeStreamLine([]byte(": comment")); ok {
		t.Fatal("comment line must not parse")
	}
	if _, ok := parseNativeStreamLine([]byte("data: {invalid")); ok {
		t.Fatal("invalid json must not parse")
	}
}

func TestNativeStreamToolCallAccumulatorReassembles(t *testing.T) {
	acc := newNativeStreamToolCallAccumulator()
	// 模拟 OpenAI 分片：首片带 id/name，后续只带 arguments；第二个调用交叉到达。
	acc.add(nativeToolCallFragment{Index: 0, ID: "call-1", Name: "metrics.query", Arguments: `{"namespace":`})
	acc.add(nativeToolCallFragment{Index: 1, ID: "call-2", Name: "resources.list", Arguments: `{"type":`})
	acc.add(nativeToolCallFragment{Index: 0, Arguments: `"SYS.ECS"}`})
	acc.add(nativeToolCallFragment{Index: 1, Arguments: `"ecs"}`})
	if !acc.pending() {
		t.Fatal("accumulator must report pending")
	}
	calls, complete := acc.build()
	if !complete || len(calls) != 2 {
		t.Fatalf("build: %+v complete=%v", calls, complete)
	}
	// 按 index 升序输出，与 provider 声明顺序一致。
	if calls[0].CallID != "call-1" || calls[0].Name != "metrics.query" || calls[0].ArgumentsJSON != `{"namespace":"SYS.ECS"}` {
		t.Fatalf("first call wrong: %+v", calls[0])
	}
	if calls[1].CallID != "call-2" || calls[1].ArgumentsJSON != `{"type":"ecs"}` {
		t.Fatalf("second call wrong: %+v", calls[1])
	}
}

func TestNativeStreamToolCallAccumulatorMissingNameIncomplete(t *testing.T) {
	acc := newNativeStreamToolCallAccumulator()
	acc.add(nativeToolCallFragment{Index: 0, Arguments: `{"a":1}`})
	if _, complete := acc.build(); complete {
		t.Fatal("fragment without name must be incomplete")
	}
}

func TestCompleteNativeStreamFinalTextRound(t *testing.T) {
	var captured nativeChatRequest
	var accept string
	srv := nativeStreamServer(t, []string{
		`data: {"choices":[{"delta":{"reasoning_content":"思考"}}]}`,
		`data: {"choices":[{"delta":{"content":"根因是"}}]}`,
		`data: {"choices":[{"delta":{"content":"CPU 饱和"}}]}`,
		`data: {"choices":[],"usage":{"total_tokens":42}}`,
		`data: [DONE]`,
	}, func(body []byte, a string) {
		accept = a
		_ = json.Unmarshal(body, &captured)
	})
	defer srv.Close()

	registry := chatTestRegistry(t, srv.URL)
	type deltaEvent struct{ phase, text string }
	var deltas []deltaEvent
	result, err := registry.CompleteNativeStream(context.Background(), "ark", []NativeMessage{{Role: "user", Content: "q"}}, nil, func(phase, text string) error {
		deltas = append(deltas, deltaEvent{phase: phase, text: text})
		return nil
	})
	if err != nil {
		t.Fatalf("complete native stream: %v", err)
	}
	if !captured.Stream || accept != "text/event-stream" {
		t.Fatalf("stream request wrong: stream=%v accept=%q", captured.Stream, accept)
	}
	if result.Content != "根因是CPU 饱和" || result.Tokens != 42 || len(result.ToolCalls) != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
	if len(deltas) != 3 || deltas[0].phase != "thinking" || deltas[1].phase != "answer" || deltas[1].text != "根因是" {
		t.Fatalf("unexpected deltas: %+v", deltas)
	}
}

func TestCompleteNativeStreamToolCallRound(t *testing.T) {
	srv := nativeStreamServer(t, []string{
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call-1","type":"function","function":{"name":"metrics.query","arguments":"{\"resource_id\":"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"r1\"}"}}]}}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"total_tokens":55}}`,
		`data: [DONE]`,
	}, nil)
	defer srv.Close()

	registry := chatTestRegistry(t, srv.URL)
	result, err := registry.CompleteNativeStream(context.Background(), "ark", []NativeMessage{{Role: "user", Content: "q"}}, nil, nil)
	if err != nil {
		t.Fatalf("tool call round: %v", err)
	}
	if len(result.ToolCalls) != 1 {
		t.Fatalf("tool calls must reassemble: %+v", result.ToolCalls)
	}
	call := result.ToolCalls[0]
	if call.CallID != "call-1" || call.Name != "metrics.query" || call.ArgumentsJSON != `{"resource_id":"r1"}` {
		t.Fatalf("tool call wrong: %+v", call)
	}
	if result.Tokens != 55 {
		t.Fatalf("tokens: %d", result.Tokens)
	}
}

// hangAfterLinesServer 写出指定行后挂起连接（配合空闲超时模拟流中断）。
func hangAfterLinesServer(t *testing.T, lines []string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for _, line := range lines {
			_, _ = io.WriteString(w, line+"\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		}
		<-r.Context().Done()
	}))
}

func TestCompleteNativeStreamInterruptedTextRoundPartial(t *testing.T) {
	withFastRetries(t)
	withStreamTimeouts(t, 80*time.Millisecond, 120*time.Millisecond)
	// 文本回答回合空闲超时中断：已聚合内容以 Partial 保留，不触发重试。
	srv := hangAfterLinesServer(t, []string{
		`data: {"choices":[{"delta":{"content":"半截回答"}}]}`,
	})
	defer srv.Close()

	registry := chatTestRegistry(t, srv.URL)
	result, err := registry.CompleteNativeStream(context.Background(), "ark", []NativeMessage{{Role: "user", Content: "q"}}, nil, func(_, _ string) error { return nil })
	if err != nil {
		t.Fatalf("interrupted text round must keep partial, got error: %v", err)
	}
	if !result.Partial || result.PartialReason != "stream_idle_timeout" || result.Content != "半截回答" {
		t.Fatalf("partial result wrong: %+v", result)
	}
}

func TestCompleteNativeStreamInterruptedToolRoundFails(t *testing.T) {
	withFastRetries(t)
	withStreamTimeouts(t, 80*time.Millisecond, 120*time.Millisecond)
	// 工具调用回合中断且已输出 delta：半截参数不可执行——
	// 不可重试错误，引擎按模型不可用如实降级（不用部分结果冒充）。
	srv := hangAfterLinesServer(t, []string{
		`data: {"choices":[{"delta":{"reasoning_content":"思考"}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"metrics.query","arguments":"{\"a\":"}}]}}]}`,
	})
	defer srv.Close()

	registry := chatTestRegistry(t, srv.URL)
	_, err := registry.CompleteNativeStream(context.Background(), "ark", []NativeMessage{{Role: "user", Content: "q"}}, nil, func(_, _ string) error { return nil })
	if err == nil || apperr.CodeOf(err) != apperr.CodeUnavailable {
		t.Fatalf("interrupted tool round must fail: %v", err)
	}
	if !strings.Contains(err.Error(), "tool call interrupted") {
		t.Fatalf("error must identify tool call interruption: %v", err)
	}
}

func TestCompleteNativeStreamToolRoundInterruptedBeforeEmitRetried(t *testing.T) {
	withFastRetries(t)
	withStreamTimeouts(t, 80*time.Millisecond, 120*time.Millisecond)
	// 未输出任何 delta 前中断（无 onDelta 回调）：可重试——
	// 首轮全部超时，最终报错但重试次数耗尽。
	srv := hangAfterLinesServer(t, []string{
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"metrics.query","arguments":"{\"a\":"}}]}}]}`,
	})
	defer srv.Close()

	registry := chatTestRegistry(t, srv.URL)
	// onDelta 为 nil：emit 是 no-op，emittedAny 保持 false——重试语义生效。
	_, err := registry.CompleteNativeStream(context.Background(), "ark", []NativeMessage{{Role: "user", Content: "q"}}, nil, nil)
	if err == nil || apperr.CodeOf(err) != apperr.CodeUnavailable {
		t.Fatalf("tool round interrupted before emit must exhaust retries: %v", err)
	}
}

func TestCompleteNativeStreamTruncatedStreamPartial(t *testing.T) {
	withFastRetries(t)
	// 服务端正常关闭但无 [DONE] 与 finish_reason：scanner 正常结束（EOF），
	// content 非空且无 tool_calls——按完整体处理还是 partial？
	// 本用例钉住当前语义：EOF 正常收尾不算中断，content 非空即有效回答。
	srv := nativeStreamServer(t, []string{
		`data: {"choices":[{"delta":{"content":"完整回答"}}]}`,
	}, nil)
	defer srv.Close()

	registry := chatTestRegistry(t, srv.URL)
	result, err := registry.CompleteNativeStream(context.Background(), "ark", []NativeMessage{{Role: "user", Content: "q"}}, nil, nil)
	if err != nil {
		t.Fatalf("EOF-terminated stream with content must be accepted: %v", err)
	}
	if result.Content != "完整回答" || result.Partial {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestCompleteNativeStreamLengthFinishPartial(t *testing.T) {
	withFastRetries(t)
	// finish_reason=length 且无工具调用：输出超限，部分内容按 output_truncated 保留。
	srv := nativeStreamServer(t, []string{
		`data: {"choices":[{"delta":{"content":" truncated"}}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"length"}]}`,
		`data: [DONE]`,
	}, nil)
	defer srv.Close()

	registry := chatTestRegistry(t, srv.URL)
	result, err := registry.CompleteNativeStream(context.Background(), "ark", []NativeMessage{{Role: "user", Content: "q"}}, nil, nil)
	if err != nil {
		t.Fatalf("length finish must not error: %v", err)
	}
	if !result.Partial || result.PartialReason != "output_truncated" || result.Content != " truncated" {
		t.Fatalf("length finish must yield partial: %+v", result)
	}
}

func TestCompleteNativeStreamLengthFinishToolCallRejected(t *testing.T) {
	withFastRetries(t)
	// finish_reason=length 且存在工具调用：参数可能截断，不可执行——诚实失败。
	srv := nativeStreamServer(t, []string{
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"metrics.query","arguments":"{\"a\":"}}]}}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"length"}]}`,
		`data: [DONE]`,
	}, nil)
	defer srv.Close()

	registry := chatTestRegistry(t, srv.URL)
	_, err := registry.CompleteNativeStream(context.Background(), "ark", []NativeMessage{{Role: "user", Content: "q"}}, nil, nil)
	if err == nil || apperr.CodeOf(err) != apperr.CodeUnavailable {
		t.Fatalf("truncated tool call must fail: %v", err)
	}
}

func TestCompleteNativeStreamAbortsOnDeltaError(t *testing.T) {
	srv := nativeStreamServer(t, []string{
		`data: {"choices":[{"delta":{"content":"部分"}}]}`,
	}, nil)
	defer srv.Close()

	registry := chatTestRegistry(t, srv.URL)
	_, err := registry.CompleteNativeStream(context.Background(), "ark", []NativeMessage{{Role: "user", Content: "q"}}, nil, func(_, _ string) error {
		return errors.New("client closed")
	})
	if err == nil || apperr.CodeOf(err) != apperr.CodeAborted {
		t.Fatalf("expected aborted error, got %v", err)
	}
}

func TestCompleteNativeStreamEmptyResponseRetried(t *testing.T) {
	withFastRetries(t)
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	registry := chatTestRegistry(t, srv.URL)
	_, err := registry.CompleteNativeStream(context.Background(), "ark", []NativeMessage{{Role: "user", Content: "q"}}, nil, nil)
	if err == nil || apperr.CodeOf(err) != apperr.CodeUnavailable {
		t.Fatalf("empty stream must fail: %v", err)
	}
	if attempts != chatStreamMaxAttempts {
		t.Fatalf("empty stream must retry %d times, got %d", chatStreamMaxAttempts, attempts)
	}
}

func TestNativeStreamingCapabilitySeparation(t *testing.T) {
	// 类型 b 执行器实现 NativeStreamCompleter；纯 HTTP 执行器（类型 a）不实现——
	// 能力分离断言保证引擎回退非流式而非报错。
	executor := NewChatCompletionExecutor(ProviderTypeB, "/chat/completions")
	if _, ok := interface{}(executor).(NativeStreamCompleter); !ok {
		t.Fatal("type b executor must implement NativeStreamCompleter")
	}
	httpExecutor := NewHTTPToolExecutor(ProviderTypeA, "/invoke")
	if _, ok := interface{}(httpExecutor).(NativeStreamCompleter); ok {
		t.Fatal("http tool executor must not implement NativeStreamCompleter")
	}
}

func TestParseNativeStreamLineFragmentsWithoutID(t *testing.T) {
	// 后续分片只有 index 与 arguments：id/name 为空串不得污染重组。
	delta, ok := parseNativeStreamLine([]byte(`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"part2"}}]}}]}`))
	if !ok || len(delta.Fragments) != 1 {
		t.Fatalf("fragment chunk must parse: %+v", delta)
	}
	if delta.Fragments[0].ID != "" || delta.Fragments[0].Name != "" || delta.Fragments[0].Arguments != "part2" {
		t.Fatalf("continuation fragment wrong: %+v", delta.Fragments[0])
	}
}

func TestNativeStreamAccumulatorEmptyBuild(t *testing.T) {
	acc := newNativeStreamToolCallAccumulator()
	calls, complete := acc.build()
	if !complete || len(calls) != 0 {
		t.Fatalf("empty accumulator must build empty: %+v", calls)
	}
	if acc.pending() {
		t.Fatal("empty accumulator must not be pending")
	}
}

func TestCompleteNativeStreamToolRoundKeepsInterstitialContent(t *testing.T) {
	// 部分模型在工具调用回合携带间插文本：content 与 tool_calls 同时保留，
	// 引擎将其作为 assistant 消息内容回填。
	srv := nativeStreamServer(t, []string{
		`data: {"choices":[{"delta":{"content":"先查一下指标"}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"metrics.query","arguments":"{}"}}]}}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
	}, nil)
	defer srv.Close()

	registry := chatTestRegistry(t, srv.URL)
	result, err := registry.CompleteNativeStream(context.Background(), "ark", []NativeMessage{{Role: "user", Content: "q"}}, nil, nil)
	if err != nil {
		t.Fatalf("interstitial round: %v", err)
	}
	if result.Content != "先查一下指标" || len(result.ToolCalls) != 1 {
		t.Fatalf("interstitial content must be kept with tool calls: %+v", result)
	}
	if strings.TrimSpace(result.ToolCalls[0].ArgumentsJSON) != "{}" {
		t.Fatalf("arguments wrong: %s", result.ToolCalls[0].ArgumentsJSON)
	}
}
