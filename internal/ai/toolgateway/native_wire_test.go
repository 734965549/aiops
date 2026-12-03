package toolgateway

import (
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
