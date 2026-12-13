package toolgateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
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

// CompleteNativeStream 实现 NativeStreamCompleter（3.7c 流式增量）：
// 与文本协议流式共用首块/空闲超时与退避骨架；content/reasoning_content 增量
// 直接回调 onDelta，tool_calls 分片按 index 重组，不对外暴露半截参数。
func (e *ChatCompletionExecutor) CompleteNativeStream(ctx context.Context, cfg ProviderConfig, messages []NativeMessage, tools []NativeToolSpec, policy OutboundPolicy, onDelta ChatModelDelta) (*NativeCompletionResult, error) {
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
		Stream:          true,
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
	for attempt := 0; attempt < chatStreamMaxAttempts; attempt++ {
		result, retryable, retryAfter, err := e.nativeStreamOnce(ctx, cfg, policy, targetURL, body, onDelta)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if retryable && attempt < chatStreamMaxAttempts-1 {
				if sleepErr := chatRetrySleep(ctx, chatRetryDelay(attempt)+retryAfter); sleepErr != nil {
					return nil, sleepErr
				}
				continue
			}
			return nil, err
		}
		return result, nil
	}
	if lastErr == nil {
		lastErr = errors.New("native model stream request failed")
	}
	return nil, lastErr
}

// nativeStreamOnce 执行一次原生协议流式请求；retryable 仅在 err 非空且尚未输出时生效。
//
// 部分结果语义与文本协议同口径，但按回合性质分流：
//   - 文本回答回合中断：已聚合 content 以 Partial 保留（用户可读到半截回答）；
//   - 工具调用回合中断：半截 arguments 不可执行，不能用部分结果冒充——
//     已输出 delta 时返回不可重试错误（引擎按模型不可用如实降级），
//     未输出任何 delta 时按可重试错误处理。
func (e *ChatCompletionExecutor) nativeStreamOnce(
	ctx context.Context,
	cfg ProviderConfig,
	policy OutboundPolicy,
	targetURL string,
	body []byte,
	onDelta ChatModelDelta,
) (streamResult *NativeCompletionResult, retryable bool, retryAfter time.Duration, streamErr error) {
	// 批次 Z5：计量口径与 streamOnce 一致（见 reportStreamAICall）。
	startedAt := time.Now()
	promptTokens, completionTokens := 0, 0
	defer func() {
		reportStreamAICall(ctx, startedAt, streamErr, promptTokens, completionTokens)
	}()
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var timedOut atomic.Bool
	receivedLine := false
	finishReason := ""
	timer := time.AfterFunc(chatStreamFirstChunkTimeout, func() {
		timedOut.Store(true)
		cancel()
	})
	defer timer.Stop()

	httpReq, err := http.NewRequestWithContext(streamCtx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return nil, false, 0, apperr.Wrap(err, apperr.CodeInternal, "build provider request failed")
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	for k, v := range cfg.Headers {
		httpReq.Header.Set(k, v)
	}
	client := newOutboundStreamHTTPClient(policy, chatStreamFirstChunkTimeout)
	resp, err := client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, 0, ctx.Err()
		}
		if timedOut.Load() {
			return nil, true, 0, apperr.New(apperr.CodeUnavailable, "model provider first chunk timeout")
		}
		return nil, true, 0, apperr.Wrap(err, apperr.CodeUnavailable, "model provider request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusTooManyRequests {
		retryAfter := parseRetryAfterDuration(resp.Header.Get("Retry-After"))
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 8*1024))
		resetAfter := parseQuotaResetHint(string(bodyBytes))
		if resetAfter <= 0 {
			resetAfter = retryAfter
		}
		rateErr := &RateLimitError{StatusCode: resp.StatusCode, RetryAfter: retryAfter, ResetAfter: resetAfter}
		return nil, true, retryAfter, apperr.Wrap(rateErr, apperr.CodeUnavailable, "model provider rate limited")
	}
	if resp.StatusCode >= 500 {
		return nil, true, 0, apperr.Newf(apperr.CodeUnavailable, "model provider returned status %d", resp.StatusCode)
	}
	if resp.StatusCode >= 300 {
		return nil, false, 0, apperr.Newf(apperr.CodeUnavailable, "model provider returned status %d", resp.StatusCode)
	}

	scanner := bufio.NewScanner(io.LimitReader(resp.Body, chatMaxResponseBytes+1))
	scanner.Buffer(make([]byte, 64*1024), chatMaxResponseBytes)
	var content strings.Builder
	accumulator := newNativeStreamToolCallAccumulator()
	tokens := 0
	totalBytes := 0
	emittedAny := false
	emit := func(phase, text string) error {
		if onDelta == nil || text == "" {
			return nil
		}
		if err := onDelta(phase, text); err != nil {
			return apperr.Wrap(err, apperr.CodeAborted, "client closed the stream")
		}
		emittedAny = true
		return nil
	}
	for scanner.Scan() {
		line := scanner.Bytes()
		totalBytes += len(line) + 1
		if totalBytes > chatMaxResponseBytes {
			return nil, false, 0, apperr.New(apperr.CodeUnavailable, "model provider response exceeds size limit")
		}
		if len(bytes.TrimSpace(line)) > 0 {
			receivedLine = true
			timer.Reset(e.effectiveStreamIdleTimeout())
		}
		delta, ok := parseNativeStreamLine(line)
		if !ok {
			continue
		}
		if delta.FinishReason != "" {
			finishReason = delta.FinishReason
		}
		if delta.Usage > 0 {
			tokens = delta.Usage
		}
		if delta.PromptTokens > 0 {
			promptTokens = delta.PromptTokens
		}
		if delta.CompletionTokens > 0 {
			completionTokens = delta.CompletionTokens
		}
		if delta.Done {
			break
		}
		for _, fragment := range delta.Fragments {
			accumulator.add(fragment)
		}
		if delta.Reasoning != "" {
			if err := emit("thinking", delta.Reasoning); err != nil {
				return nil, false, 0, err
			}
		}
		if delta.Content != "" {
			content.WriteString(delta.Content)
			if err := emit("answer", delta.Content); err != nil {
				return nil, false, 0, err
			}
		}
	}
	// 中断分流：工具回合半截参数不可执行，文本回合保留部分回答。
	interruptedToolRound := func(reason string) (*NativeCompletionResult, bool, time.Duration, error) {
		if accumulator.pending() {
			if emittedAny {
				return nil, false, 0, apperr.Newf(apperr.CodeUnavailable, "model provider native stream tool call interrupted: %s", reason)
			}
			return nil, true, 0, apperr.Newf(apperr.CodeUnavailable, "model provider %s", reason)
		}
		if emittedAny {
			return partialNativeStreamResult(content.String(), tokens, reason), false, 0, nil
		}
		return nil, true, 0, apperr.Newf(apperr.CodeUnavailable, "model provider %s", reason)
	}
	if err := scanner.Err(); err != nil {
		if ctx.Err() != nil {
			return nil, false, 0, ctx.Err()
		}
		if timedOut.Load() {
			reason := "stream_first_chunk_timeout"
			if receivedLine {
				reason = "stream_idle_timeout"
			}
			return interruptedToolRound(reason)
		}
		return interruptedToolRound("stream_read_error")
	}
	finalContent := content.String()
	if accumulator.pending() {
		calls, complete := accumulator.build()
		if !complete {
			// 分片不全（缺 name）：与中断同理——不可执行，如实失败。
			return nil, false, 0, apperr.New(apperr.CodeUnavailable, "model provider native stream produced incomplete tool call")
		}
		if isLengthFinishReason(finishReason) {
			// 输出超限截断的工具回合参数不完整，不可执行。
			return nil, false, 0, apperr.New(apperr.CodeUnavailable, "model provider native stream tool call truncated by output limit")
		}
		return &NativeCompletionResult{Content: finalContent, ToolCalls: calls, Tokens: tokens}, false, 0, nil
	}
	if isLengthFinishReason(finishReason) {
		return partialNativeStreamResult(finalContent, tokens, "output_truncated"), false, 0, nil
	}
	if strings.TrimSpace(finalContent) == "" {
		if emittedAny {
			return partialNativeStreamResult(finalContent, tokens, "empty_model_response"), false, 0, nil
		}
		return nil, true, 0, apperr.New(apperr.CodeUnavailable, "empty model response")
	}
	return &NativeCompletionResult{Content: finalContent, Tokens: tokens}, false, 0, nil
}

// partialNativeStreamResult 包装文本回答回合的部分结果；不触发重试。
func partialNativeStreamResult(content string, tokens int, reason string) *NativeCompletionResult {
	return &NativeCompletionResult{
		Content: content, Tokens: tokens,
		Partial: true, PartialReason: reason,
	}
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

// CompleteNativeStream 通过指定 provider 执行原生协议流式补全（3.7c）。
// 执行器未实现 NativeStreamCompleter 时返回 FAILED_PRECONDITION——
// 调用方（引擎）回退非流式 native 路径，不视为错误。
func (r *ProviderRegistry) CompleteNativeStream(ctx context.Context, providerID string, messages []NativeMessage, tools []NativeToolSpec, onDelta ChatModelDelta) (*NativeCompletionResult, error) {
	cfg, completer, policy, err := r.chatCompleter(providerID)
	if err != nil {
		return nil, err
	}
	native, ok := completer.(NativeStreamCompleter)
	if !ok {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "provider does not support native streaming")
	}
	if err := ValidateOutboundURL(ctx, cfg.BaseURL, policy); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeFailedPrecondition, "provider base_url is invalid")
	}
	return native.CompleteNativeStream(ctx, cfg, messages, tools, policy, onDelta)
}
