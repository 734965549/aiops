package toolgateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func nativeToolCallResponse() map[string]any {
	return map[string]any{
		"choices": []any{map[string]any{"message": map[string]any{
			"role":    "assistant",
			"content": "",
			"tool_calls": []any{map[string]any{
				"id":   "call-1",
				"type": "function",
				"function": map[string]any{"name": "metrics.query", "arguments": `{"resource_id":"r1"}`},
			}},
		}}},
		"usage": map[string]any{"total_tokens": 55},
	}
}

func TestCompleteNativeParsesToolCalls(t *testing.T) {
	var captured nativeChatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &captured)
		_ = json.NewEncoder(w).Encode(nativeToolCallResponse())
	}))
	defer srv.Close()

	registry := chatTestRegistry(t, srv.URL+"/api/v3")
	if !registry.SupportsNativeTools("ark") {
		t.Fatal("type b executor must report native support")
	}
	result, err := registry.CompleteNative(context.Background(), "ark", []NativeMessage{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "q"},
	}, []NativeToolSpec{{Name: "metrics.query", Description: "查询指标", ParametersJSON: `{"type":"object"}`}})
	if err != nil {
		t.Fatalf("complete native: %v", err)
	}
	if len(result.ToolCalls) != 1 || result.ToolCalls[0].CallID != "call-1" || result.ToolCalls[0].Name != "metrics.query" {
		t.Fatalf("tool calls must parse: %+v", result.ToolCalls)
	}
	if result.ToolCalls[0].ArgumentsJSON != `{"resource_id":"r1"}` {
		t.Fatalf("arguments must pass through: %s", result.ToolCalls[0].ArgumentsJSON)
	}
	if result.Tokens != 55 {
		t.Fatalf("tokens: %d", result.Tokens)
	}
	// 请求必须携带 tools 定义。
	if len(captured.Tools) != 1 || captured.Tools[0].Function.Name != "metrics.query" {
		t.Fatalf("request must carry tool specs: %+v", captured.Tools)
	}
}

func TestCompleteNativeFinalTextAccepted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(chatCompletionResponse("根因是 CPU 饱和"))
	}))
	defer srv.Close()

	registry := chatTestRegistry(t, srv.URL+"/api/v3")
	result, err := registry.CompleteNative(context.Background(), "ark", []NativeMessage{{Role: "user", Content: "q"}}, nil)
	if err != nil {
		t.Fatalf("final text response must be valid: %v", err)
	}
	if result.Content != "根因是 CPU 饱和" || len(result.ToolCalls) != 0 {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestCompleteNativeEmptyResponseRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(chatCompletionResponse(""))
	}))
	defer srv.Close()

	registry := chatTestRegistry(t, srv.URL+"/api/v3")
	if _, err := registry.CompleteNative(context.Background(), "ark", []NativeMessage{{Role: "user", Content: "q"}}, nil); err == nil {
		t.Fatal("response with neither content nor tool calls must fail")
	}
}

func TestCompleteNativeToolResultRoundTrip(t *testing.T) {
	var captured nativeChatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &captured)
		_ = json.NewEncoder(w).Encode(chatCompletionResponse("final"))
	}))
	defer srv.Close()

	registry := chatTestRegistry(t, srv.URL+"/api/v3")
	_, err := registry.CompleteNative(context.Background(), "ark", []NativeMessage{
		{Role: "user", Content: "q"},
		{Role: "assistant", ToolCalls: []NativeToolCall{{CallID: "c1", Name: "metrics.query", ArgumentsJSON: "{}"}}},
		{Role: "tool", CallID: "c1", Content: "cpu 91%"},
	}, nil)
	if err != nil {
		t.Fatalf("round trip: %v", err)
	}
	if len(captured.Messages) != 3 {
		t.Fatalf("message count: %d", len(captured.Messages))
	}
	toolMsg := captured.Messages[2]
	if toolMsg.Role != "tool" || toolMsg.ToolCallID != "c1" || toolMsg.Content != "cpu 91%" {
		t.Fatalf("tool result message wrong: %+v", toolMsg)
	}
	assistantMsg := captured.Messages[1]
	if len(assistantMsg.ToolCalls) != 1 || assistantMsg.ToolCalls[0].ID != "c1" {
		t.Fatalf("assistant tool calls must serialize: %+v", assistantMsg)
	}
}
