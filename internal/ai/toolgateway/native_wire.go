package toolgateway

import "encoding/json"

// 原生 function calling 的 OpenAI 兼容 wire 格式（adr 决策 3）。
// 与文本协议共用同一 /chat/completions 端点；差别仅在 tools 字段下发、
// 消息可携带 tool_calls/tool_call_id，响应解析 tool_calls 数组。

type nativeToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type nativeTool struct {
	Type     string            `json:"type"` // 固定 "function"
	Function nativeToolFunction `json:"function"`
}

type nativeToolCallWire struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// nativeMessage 是原生协议请求/响应消息：
// assistant 消息可携带 tool_calls；tool 角色消息携带 tool_call_id 与执行结果。
type nativeMessage struct {
	Role       string              `json:"role"`
	Content    string              `json:"content,omitempty"`
	ToolCalls  []nativeToolCallWire `json:"tool_calls,omitempty"`
	ToolCallID string              `json:"tool_call_id,omitempty"`
}

// toNativeWire 把引擎侧消息转换为 wire 格式。
func toNativeWire(messages []NativeMessage) []nativeMessage {
	out := make([]nativeMessage, 0, len(messages))
	for _, m := range messages {
		wire := nativeMessage{Role: m.Role, Content: m.Content}
		if m.Role == "tool" {
			wire.ToolCallID = m.CallID
		}
		for _, call := range m.ToolCalls {
			wc := nativeToolCallWire{ID: call.CallID, Type: "function"}
			wc.Function.Name = call.Name
			wc.Function.Arguments = call.ArgumentsJSON
			wire.ToolCalls = append(wire.ToolCalls, wc)
		}
		out = append(out, wire)
	}
	return out
}

// toNativeToolSpecs 把引擎侧工具定义转换为 wire 格式。
func toNativeToolSpecs(specs []NativeToolSpec) []nativeTool {
	out := make([]nativeTool, 0, len(specs))
	for _, spec := range specs {
		fn := nativeToolFunction{Name: spec.Name, Description: spec.Description}
		if spec.ParametersJSON != "" {
			fn.Parameters = json.RawMessage(spec.ParametersJSON)
		}
		out = append(out, nativeTool{Type: "function", Function: fn})
	}
	return out
}

// nativeResponseMessage 是响应侧消息：content 为最终文本，tool_calls 为调用请求。
type nativeResponseMessage struct {
	Content   string              `json:"content"`
	ToolCalls []nativeToolCallWire `json:"tool_calls,omitempty"`
}

// parseNativeToolCalls 把 wire 调用转换为引擎侧类型。
func parseNativeToolCalls(wire []nativeToolCallWire) []NativeToolCall {
	out := make([]NativeToolCall, 0, len(wire))
	for _, wc := range wire {
		out = append(out, NativeToolCall{
			CallID:        wc.ID,
			Name:          wc.Function.Name,
			ArgumentsJSON: wc.Function.Arguments,
		})
	}
	return out
}

// nativeChatRequest 是原生 tools 协议请求体；与文本协议共用端点与鉴权。
type nativeChatRequest struct {
	Model          string          `json:"model"`
	Messages       []nativeMessage `json:"messages"`
	Tools          []nativeTool    `json:"tools,omitempty"`
	Temperature    float64         `json:"temperature"`
	ReasoningEffort string         `json:"reasoning_effort,omitempty"`
	MaxTokens      int             `json:"max_tokens,omitempty"`
}

// nativeChatResponse 是原生协议响应；有效性判定与文本协议不同——
// content 为空但 tool_calls 非空是合法的工具调用回合。
type nativeChatResponse struct {
	Choices []struct {
		Message nativeResponseMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		TotalTokens int `json:"total_tokens"`
	} `json:"usage"`
}
