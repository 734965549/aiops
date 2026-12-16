package toolgateway

import "context"

// 原生 function calling 协议类型（adr 决策 3）。
// 类型 b provider（OpenAI 兼容）已确认支持原生 tools；工具定义从注册表生成
// 随请求下发作为主协议，不支持的 provider 回退文本协议并在审计记录
// tool_protocol 等级。未开放的执行类工具永不进入模型可见清单。

// NativeToolSpec 是下发给模型的工具定义。
type NativeToolSpec struct {
	// Name 是工具编码，如 metrics.query。
	Name string
	// Description 是模型可见的工具用途说明。
	Description string
	// ParametersJSON 是参数 JSON Schema 的序列化形式。
	ParametersJSON string
}

// NativeToolCall 是模型发起的一次工具调用。
type NativeToolCall struct {
	// CallID 是 provider 分配的调用标识，回填工具结果时原样携带。
	CallID string
	// Name 是工具编码。
	Name string
	// ArgumentsJSON 是模型生成的参数 JSON；平台按注册表 Schema 校验后执行。
	ArgumentsJSON string
}

// NativeToolResult 是工具执行结果，回填给模型继续对话。
type NativeToolResult struct {
	CallID  string
	Content string
}

// NativeMessage 是原生协议下的一条对话消息。
// Role 为 system/user/assistant/tool；assistant 消息可携带 ToolCalls，
// tool 消息携带 CallID 与执行结果内容。
type NativeMessage struct {
	Role    string
	Content string
	// Images 是用户消息附图的 data URL 数组（批次 4.1 多模态）：
	// 仅 user 角色消息有意义，wire 序列化为 OpenAI 兼容 content parts。
	Images    []string
	ToolCalls []NativeToolCall
	CallID    string
}

// NativeCompletionResult 是原生协议补全结果：
// 模型要么发起工具调用（ToolCalls 非空），要么输出自由文本最终回答
//（Content 非空）——adr 决策 4：不再解析任何 JSON 信封。
type NativeCompletionResult struct {
	Content   string
	ToolCalls []NativeToolCall
	Tokens    int
	// Partial 与文本协议同义：流式中断但已聚合部分内容。
	Partial       bool
	PartialReason string
}

// NativeChatCompleter 是支持原生 function calling 的可选执行器能力。
// application/engine 通过类型断言探测；未实现时回退文本协议。
type NativeChatCompleter interface {
	CompleteNative(ctx context.Context, cfg ProviderConfig, messages []NativeMessage, tools []NativeToolSpec, policy OutboundPolicy) (*NativeCompletionResult, error)
}

// NativeStreamCompleter 是原生协议流式增量的可选执行器能力（3.7c）。
// 与 NativeChatCompleter 分离断言：支持原生 tools 不代表必须支持流式——
// 未实现时引擎回退非流式 native 路径，只是没有 token 级增量推送。
type NativeStreamCompleter interface {
	CompleteNativeStream(ctx context.Context, cfg ProviderConfig, messages []NativeMessage, tools []NativeToolSpec, policy OutboundPolicy, onDelta ChatModelDelta) (*NativeCompletionResult, error)
}

// NativeChatClient 是 engine 层使用的原生工具调用端口。
type NativeChatClient interface {
	// SupportsNativeTools 报告指定 provider 是否支持原生协议。
	SupportsNativeTools(providerID string) bool
	// CompleteNative 执行一轮原生协议补全。
	CompleteNative(ctx context.Context, providerID string, messages []NativeMessage, tools []NativeToolSpec) (*NativeCompletionResult, error)
}

// NativeChatStreamClient 是原生协议流式增量的可选客户端能力（3.7c）。
// 由 ProviderRegistry 实现；application 适配层经类型断言探测，
// 未实现时引擎以非流式 native 运行（能力降级而非错误）。
type NativeChatStreamClient interface {
	CompleteNativeStream(ctx context.Context, providerID string, messages []NativeMessage, tools []NativeToolSpec, onDelta ChatModelDelta) (*NativeCompletionResult, error)
}
