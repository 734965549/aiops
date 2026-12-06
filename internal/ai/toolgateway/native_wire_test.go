package toolgateway

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestToNativeWireToolMessages(t *testing.T) {
	wire := toNativeWire([]NativeMessage{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "q"},
		{Role: "assistant", ToolCalls: []NativeToolCall{{CallID: "c1", Name: "metrics.query", ArgumentsJSON: `{"a":1}`}}},
		{Role: "tool", CallID: "c1", Content: "result"},
	})
	if len(wire) != 4 {
		t.Fatalf("wire message count: %d", len(wire))
	}
	assistant := wire[2]
	if len(assistant.ToolCalls) != 1 || assistant.ToolCalls[0].ID != "c1" || assistant.ToolCalls[0].Function.Name != "metrics.query" {
		t.Fatalf("assistant tool call wrong: %+v", assistant.ToolCalls[0])
	}
	tool := wire[3]
	if tool.ToolCallID != "c1" || tool.Content != "result" {
		t.Fatalf("tool message must carry call id: %+v", tool)
	}
}

func TestToNativeToolSpecsParameters(t *testing.T) {
	specs := toNativeToolSpecs([]NativeToolSpec{{
		Name: "metrics.query", Description: "查询指标", ParametersJSON: `{"type":"object"}`,
	}})
	if len(specs) != 1 || specs[0].Type != "function" {
		t.Fatalf("spec type must be function: %+v", specs)
	}
	if !strings.Contains(string(specs[0].Function.Parameters), "object") {
		t.Fatalf("parameters must pass through: %s", specs[0].Function.Parameters)
	}
}

func TestParseNativeToolCallsRoundTrip(t *testing.T) {
	wire := toNativeWire([]NativeMessage{
		{Role: "assistant", ToolCalls: []NativeToolCall{{CallID: "c9", Name: "logs.query", ArgumentsJSON: `{"x":2}`}}},
	})
	calls := parseNativeToolCalls(wire[0].ToolCalls)
	if len(calls) != 1 || calls[0].CallID != "c9" || calls[0].Name != "logs.query" || calls[0].ArgumentsJSON != `{"x":2}` {
		t.Fatalf("round trip mismatch: %+v", calls)
	}
}

func TestToNativeWireMultimodalUserMessage(t *testing.T) {
	// 批次 4.1：user 消息带图序列化为 OpenAI 兼容 content parts（text + image_url），
	// 与文本协议多模态形状一致；空白图片条目被剔除。
	wire := toNativeWire([]NativeMessage{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "分析这张截图", Images: []string{"data:image/png;base64,AAA", "  ", "data:image/png;base64,BBB"}},
	})
	if len(wire) != 2 {
		t.Fatalf("wire len = %d", len(wire))
	}
	// system 纯文本保持字符串形态。
	if s, ok := wire[0].Content.(string); !ok || s != "sys" {
		t.Fatalf("system content = %#v", wire[0].Content)
	}
	parts, ok := wire[1].Content.([]chatContentPart)
	if !ok {
		t.Fatalf("user content must be parts array, got %T", wire[1].Content)
	}
	if len(parts) != 3 {
		t.Fatalf("parts len = %d (blank image must be dropped)", len(parts))
	}
	if parts[0].Type != "text" || parts[0].Text != "分析这张截图" {
		t.Fatalf("text part = %+v", parts[0])
	}
	if parts[1].Type != "image_url" || parts[1].ImageURL == nil || parts[1].ImageURL.URL != "data:image/png;base64,AAA" {
		t.Fatalf("image part 1 = %+v", parts[1])
	}
	if parts[2].ImageURL.URL != "data:image/png;base64,BBB" {
		t.Fatalf("image part 2 = %+v", parts[2])
	}
	// JSON 形状断言：与 OpenAI 兼容多模态格式一致。
	raw, err := json.Marshal(wire[1])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, `"type":"image_url"`) || !strings.Contains(text, `"url":"data:image/png;base64,AAA"`) {
		t.Fatalf("wire json missing multimodal shape: %s", text)
	}
}

func TestToNativeWireImagesIgnoredOnNonUser(t *testing.T) {
	// 非 user 角色不序列化图片（assistant/tool 消息无多模态语义）。
	wire := toNativeWire([]NativeMessage{
		{Role: "assistant", Content: "answer", Images: []string{"data:image/png;base64,AAA"}},
		{Role: "tool", Content: "result", CallID: "c1", Images: []string{"data:image/png;base64,AAA"}},
	})
	for i, w := range wire {
		if _, isParts := w.Content.([]chatContentPart); isParts {
			t.Fatalf("message %d must stay plain text", i)
		}
	}
}

func TestToNativeWireEmptyContentOmitted(t *testing.T) {
	// 空 content 不序列化（omitempty 对 nil 生效）——assistant 纯 tool_calls 回合。
	wire := toNativeWire([]NativeMessage{
		{Role: "assistant", ToolCalls: []NativeToolCall{{CallID: "c1", Name: "metrics.query", ArgumentsJSON: "{}"}}},
	})
	raw, err := json.Marshal(wire[0])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(raw), `"content"`) {
		t.Fatalf("empty content must be omitted: %s", raw)
	}
	if !strings.Contains(string(raw), `"tool_calls"`) {
		t.Fatalf("tool_calls missing: %s", raw)
	}
}
