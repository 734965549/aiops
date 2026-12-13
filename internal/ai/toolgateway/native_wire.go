package toolgateway

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
)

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
// Content 纯文本时为字符串，带图片时为多模态 content 数组（复用文本协议
// 的 chatContentPart 形状——同一 OpenAI 兼容端点同一序列化语义，migration 0059）。
type nativeMessage struct {
	Role       string              `json:"role"`
	Content    any                 `json:"content,omitempty"`
	ToolCalls  []nativeToolCallWire `json:"tool_calls,omitempty"`
	ToolCallID string              `json:"tool_call_id,omitempty"`
}

// toNativeWire 把引擎侧消息转换为 wire 格式。
// 多模态分流：user 消息带图时序列化为 content parts（text + image_url），
// 其余消息保持纯文本字符串；空 content 不序列化（omitempty 对 nil 生效）。
func toNativeWire(messages []NativeMessage) []nativeMessage {
	out := make([]nativeMessage, 0, len(messages))
	for _, m := range messages {
		wire := nativeMessage{Role: m.Role}
		if m.Role == "user" && len(m.Images) > 0 {
			parts := make([]chatContentPart, 0, len(m.Images)+1)
			parts = append(parts, chatContentPart{Type: "text", Text: m.Content})
			for _, image := range m.Images {
				image = strings.TrimSpace(image)
				if image == "" {
					continue
				}
				parts = append(parts, chatContentPart{Type: "image_url", ImageURL: &chatImageURL{URL: image}})
			}
			wire.Content = parts
		} else if m.Content != "" {
			wire.Content = m.Content
		}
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
	// Stream 为 true 时请求 OpenAI 兼容 SSE 流式响应（3.7c）。
	Stream bool `json:"stream,omitempty"`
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

// nativeStreamDelta 是原生协议一行 "data: {...}" 的解析结果（3.7c 流式增量）。
// content/reasoning_content 语义与文本协议一致；tool_calls 以分片形式下发，
// 每片只携带 index 与增量字段，重组由 nativeStreamToolCallAccumulator 完成。
type nativeStreamDelta struct {
	Content          string
	Reasoning        string
	Fragments        []nativeToolCallFragment
	Usage            int
	PromptTokens     int
	CompletionTokens int
	Done             bool
	FinishReason     string
}

// nativeToolCallFragment 是流式 tool_calls 的一个分片。
// 首个分片通常携带 id 与 function.name，arguments 跨分片逐段拼接。
type nativeToolCallFragment struct {
	Index     int
	ID        string
	Name      string
	Arguments string
}

// parseNativeStreamLine 解析单行 SSE；非 data 行/注释/非法 JSON 返回 ok=false。
func parseNativeStreamLine(line []byte) (nativeStreamDelta, bool) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || trimmed[0] == ':' {
		return nativeStreamDelta{}, false
	}
	if !bytes.HasPrefix(trimmed, []byte("data:")) {
		return nativeStreamDelta{}, false
	}
	payload := bytes.TrimSpace(trimmed[len("data:"):])
	if len(payload) == 0 {
		return nativeStreamDelta{}, false
	}
	if bytes.Equal(payload, []byte("[DONE]")) {
		return nativeStreamDelta{Done: true}, true
	}
	var chunk struct {
		Choices []struct {
			Delta struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
				ToolCalls        []struct {
					Index    int    `json:"index"`
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			TotalTokens      int `json:"total_tokens"`
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(payload, &chunk); err != nil {
		return nativeStreamDelta{}, false
	}
	delta := nativeStreamDelta{
		Usage:            chunk.Usage.TotalTokens,
		PromptTokens:     chunk.Usage.PromptTokens,
		CompletionTokens: chunk.Usage.CompletionTokens,
	}
	if len(chunk.Choices) > 0 {
		delta.Content = chunk.Choices[0].Delta.Content
		delta.Reasoning = chunk.Choices[0].Delta.ReasoningContent
		delta.FinishReason = strings.TrimSpace(chunk.Choices[0].FinishReason)
		for _, call := range chunk.Choices[0].Delta.ToolCalls {
			delta.Fragments = append(delta.Fragments, nativeToolCallFragment{
				Index:     call.Index,
				ID:        strings.TrimSpace(call.ID),
				Name:      strings.TrimSpace(call.Function.Name),
				Arguments: call.Function.Arguments,
			})
		}
	}
	return delta, true
}

// nativeStreamToolCallAccumulator 按 index 重组流式 tool_calls 分片。
// 分片乱序/交叉到达时按 index 独立累积；最终按 index 升序输出，
// 与 provider 声明的调用顺序一致。
type nativeStreamToolCallAccumulator struct {
	calls map[int]*nativeStreamCallState
}

type nativeStreamCallState struct {
	id   string
	name string
	args strings.Builder
}

func newNativeStreamToolCallAccumulator() *nativeStreamToolCallAccumulator {
	return &nativeStreamToolCallAccumulator{calls: map[int]*nativeStreamCallState{}}
}

// add 合并一个分片；空字段不覆盖已累积内容（后续分片通常只带 arguments）。
func (a *nativeStreamToolCallAccumulator) add(fragment nativeToolCallFragment) {
	state, ok := a.calls[fragment.Index]
	if !ok {
		state = &nativeStreamCallState{}
		a.calls[fragment.Index] = state
	}
	if fragment.ID != "" {
		state.id = fragment.ID
	}
	if fragment.Name != "" {
		state.name = fragment.Name
	}
	state.args.WriteString(fragment.Arguments)
}

// pending 报告是否存在已累积的调用分片（流中断判定时区分文本回合与工具回合）。
func (a *nativeStreamToolCallAccumulator) pending() bool {
	return len(a.calls) > 0
}

// build 按 index 升序输出重组后的调用；任一条 name 为空视为不完整分片，
// 返回 ok=false——半截参数不可执行，调用方按诚实失败处理。
func (a *nativeStreamToolCallAccumulator) build() ([]NativeToolCall, bool) {
	if len(a.calls) == 0 {
		return nil, true
	}
	indexes := make([]int, 0, len(a.calls))
	for index := range a.calls {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	out := make([]NativeToolCall, 0, len(indexes))
	for _, index := range indexes {
		state := a.calls[index]
		if state.name == "" {
			return nil, false
		}
		out = append(out, NativeToolCall{
			CallID:        state.id,
			Name:          state.name,
			ArgumentsJSON: state.args.String(),
		})
	}
	return out, true
}
