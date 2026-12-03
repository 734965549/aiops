package toolgateway

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
)

// 原生 function calling 执行器实现（adr 决策 3）：与文本协议共用端点、
// 鉴权、出站校验、超时与重试骨架；差别在请求携带 tools、消息可含
// tool_calls/tool_call_id，响应有效性按"有 content 或有 tool_calls"判定。

// CompleteNative 实现 NativeChatCompleter：执行一轮原生协议补全。
// messages 必须完整携带会话历史（含 assistant tool_calls 与 tool 结果回填），
// 引擎循环负责维护该序列。
func (e *ChatCompletionExecutor) CompleteNative(ctx context.Context, cfg ProviderConfig, messages []NativeMessage, tools []NativeToolSpec, policy OutboundPolicy) (*NativeCompletionResult, error) {
	if err := e.Validate(cfg); err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "native messages are required")
	}
	body, err := json.Marshal(nativeChatRequest{
		Model:           cfg.Model,
		Messages:        toNativeWire(messages),
		Tools:           toNativeToolSpecs(tools),
		Temperature:     0.2,
		ReasoningEffort: cfg.ReasoningEffort,
		MaxTokens:       e.effectiveMaxOutputTokens(cfg),
	})
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "build native model request failed")
	}
	timeout := time.Duration(cfg.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 300 * time.Second
	}
	targetURL, err := joinProviderURL(cfg.BaseURL, e.requestPath)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeFailedPrecondition, "provider base_url is invalid")
	}
	if err := ValidateOutboundURL(ctx, targetURL, policy); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeFailedPrecondition, "provider target url is invalid")
	}

	var lastErr error
	for attempt := 0; attempt < chatMaxAttempts; attempt++ {
		result, retry, err := e.callModelNative(ctx, cfg, policy, timeout, targetURL, body)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			if retry {
				if attempt < chatMaxAttempts-1 {
					if sleepErr := chatRetrySleep(ctx, chatRetryDelay(attempt)); sleepErr != nil {
						return nil, sleepErr
					}
				}
				continue
			}
			return nil, err
		}
		return result, nil
	}
	if lastErr == nil {
		lastErr = errors.New("native model request failed")
	}
	return nil, lastErr
}

// callModelNative 执行单次原生协议往返；有效性按 adr 决策 4 判定——
// content 非空（最终回答）或 tool_calls 非空（工具调用回合）均为合法响应。
func (e *ChatCompletionExecutor) callModelNative(ctx context.Context, cfg ProviderConfig, policy OutboundPolicy, timeout time.Duration, targetURL string, body []byte) (*NativeCompletionResult, bool, error) {
	data, retry, err := e.doChatRequest(ctx, cfg, policy, timeout, targetURL, body)
	if err != nil {
		return nil, retry, err
	}
	var parsed nativeChatResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, true, apperr.Wrap(err, apperr.CodeUnavailable, "decode native model response failed")
	}
	if len(parsed.Choices) == 0 {
		return nil, true, apperr.New(apperr.CodeUnavailable, "empty native model response")
	}
	message := parsed.Choices[0].Message
	result := &NativeCompletionResult{
		Content:   message.Content,
		ToolCalls: parseNativeToolCalls(message.ToolCalls),
		Tokens:    parsed.Usage.TotalTokens,
	}
	if strings.TrimSpace(result.Content) == "" && len(result.ToolCalls) == 0 {
		return nil, true, apperr.New(apperr.CodeUnavailable, "native model response carries neither content nor tool calls")
	}
	return result, false, nil
}

// SupportsNativeTools 报告指定 provider 是否支持原生 function calling。
// 判定依据是执行器能力断言：类型 b 执行器实现 NativeChatCompleter 即支持。
func (r *ProviderRegistry) SupportsNativeTools(providerID string) bool {
	if r == nil {
		return false
	}
	providerID = strings.TrimSpace(providerID)
	r.mu.RLock()
	cfg, ok := r.providers[providerID]
	exec, hasExec := r.executors[cfg.Type]
	r.mu.RUnlock()
	if !ok || !cfg.Enabled || !hasExec {
		return false
	}
	_, supported := exec.(NativeChatCompleter)
	return supported
}

// CompleteNative 通过指定 provider 执行原生协议补全。
// 执行器未实现 NativeChatCompleter 时返回 FAILED_PRECONDITION——
// 调用方（引擎）应回退文本协议并在审计记录 tool_protocol=text。
func (r *ProviderRegistry) CompleteNative(ctx context.Context, providerID string, messages []NativeMessage, tools []NativeToolSpec) (*NativeCompletionResult, error) {
	cfg, completer, policy, err := r.chatCompleter(providerID)
	if err != nil {
		return nil, err
	}
	native, ok := completer.(NativeChatCompleter)
	if !ok {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "provider does not support native tool calling")
	}
	if err := ValidateOutboundURL(ctx, cfg.BaseURL, policy); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeFailedPrecondition, "provider base_url is invalid")
	}
	return native.CompleteNative(ctx, cfg, messages, tools, policy)
}
