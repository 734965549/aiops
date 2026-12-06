package application

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/toolgateway"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// fakeNativeChatClient 同时实现文本与原生协议端口，按配置返回原生应答。
type fakeNativeChatClient struct {
	fakeChatClient
	nativeScript []*toolgateway.NativeCompletionResult
	nativeCalls  int
	nativeTools  [][]string // 每次调用收到的工具名清单
}

func (f *fakeNativeChatClient) SupportsNativeTools(providerID string) bool {
	return providerID == f.providerID
}

func (f *fakeNativeChatClient) CompleteNative(_ context.Context, providerID string, messages []toolgateway.NativeMessage, tools []toolgateway.NativeToolSpec) (*toolgateway.NativeCompletionResult, error) {
	f.nativeCalls++
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		names = append(names, t.Name)
	}
	f.nativeTools = append(f.nativeTools, names)
	if len(f.nativeScript) > 0 {
		r := f.nativeScript[0]
		f.nativeScript = f.nativeScript[1:]
		return r, nil
	}
	return &toolgateway.NativeCompletionResult{Content: "native final"}, nil
}

func TestEngineV2PathProducesNativeAnswer(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	native := &fakeNativeChatClient{
		fakeChatClient: fakeChatClient{providerID: chat.providerID},
		nativeScript: []*toolgateway.NativeCompletionResult{
			{Content: "## 结论\nCPU 持续性饱和 (ev-1)。"},
		},
	}
	svc.chat = native
	svc.SetEngineV2Enabled(true)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1", TimeRange: "30m"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "帮我分析这个告警",
	})
	if err != nil {
		t.Fatalf("send message: %v", err)
	}
	if result.Status != chatStatusOK {
		t.Fatalf("status = %q", result.Status)
	}
	if !strings.Contains(result.Answer.Summary, "CPU 持续性饱和") {
		t.Fatalf("answer must come from native free text: %q", result.Answer.Summary)
	}
	if native.nativeCalls == 0 {
		t.Fatal("native completer must be invoked in v2 path")
	}
}

func TestEngineV2DisabledUsesLegacyLoop(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	native := &fakeNativeChatClient{
		fakeChatClient: *chat,
		nativeScript:   []*toolgateway.NativeCompletionResult{{Content: "native"}},
	}
	svc.chat = native
	// 不开关：即使 provider 支持原生也走旧循环。
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1", TimeRange: "30m"})
	_, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析告警",
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if native.nativeCalls != 0 {
		t.Fatalf("legacy path must not invoke native completer: %d", native.nativeCalls)
	}
}

func TestEngineV2ToolCallRoundExecutes(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	native := &fakeNativeChatClient{
		fakeChatClient: fakeChatClient{providerID: chat.providerID},
		nativeScript: []*toolgateway.NativeCompletionResult{
			{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c1", Name: chatToolMetricsQuery, ArgumentsJSON: `{"namespace":"SYS.ECS"}`}}},
			{Content: "工具补采后结论"},
		},
	}
	svc.chat = native
	svc.SetEngineV2Enabled(true)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1", TimeRange: "30m"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析告警",
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if result.Answer.Summary != "工具补采后结论" {
		t.Fatalf("tool round must converge to final text: %q", result.Answer.Summary)
	}
	if native.nativeCalls != 2 {
		t.Fatalf("expect 2 native rounds (tool call + final): %d", native.nativeCalls)
	}
	// 工具定义必须下发且不含执行类。
	if len(native.nativeTools) == 0 || len(native.nativeTools[0]) == 0 {
		t.Fatal("tool specs must be sent with native request")
	}
	for _, name := range native.nativeTools[0] {
		if strings.Contains(name, "execution") {
			t.Fatalf("execution tool must never be visible: %s", name)
		}
	}
}

func TestEngineV2ImagesFallbackLegacy(t *testing.T) {
	// 图片输入不参与新引擎（native 协议首版未覆盖视觉），判定层直接排除。
	svc, _, _, chat, _, _ := newChatTestService(t)
	native := &fakeNativeChatClient{fakeChatClient: *chat}
	svc.chat = native
	svc.SetEngineV2Enabled(true)
	if svc.useEngineV2(native.providerID, []string{"data:image/png;base64,aGVsbG8="}) {
		t.Fatal("images must exclude engine v2 path")
	}
	if !svc.useEngineV2(native.providerID, nil) {
		t.Fatal("no images + native support + enabled must select v2")
	}
	svc.SetEngineV2Enabled(false)
	if svc.useEngineV2(native.providerID, nil) {
		t.Fatal("disabled switch must exclude v2")
	}
}

// fakeNativeStreamChatClient 在 fakeNativeChatClient 之上实现流式端口（3.7c）。
type fakeNativeStreamChatClient struct {
	fakeNativeChatClient
	streamCalls int
}

func (f *fakeNativeStreamChatClient) CompleteNativeStream(_ context.Context, providerID string, messages []toolgateway.NativeMessage, tools []toolgateway.NativeToolSpec, onDelta toolgateway.ChatModelDelta) (*toolgateway.NativeCompletionResult, error) {
	f.streamCalls++
	result, err := f.CompleteNative(nil, providerID, messages, tools)
	if err != nil {
		return nil, err
	}
	if onDelta != nil && result.Content != "" {
		if err := onDelta("answer", result.Content); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func TestEngineV2StreamingEmitsDeltasWithSink(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	native := &fakeNativeStreamChatClient{
		fakeNativeChatClient: fakeNativeChatClient{
			fakeChatClient: fakeChatClient{providerID: chat.providerID},
			nativeScript:   []*toolgateway.NativeCompletionResult{{Content: "流式结论", Tokens: 20}},
		},
	}
	svc.chat = native
	svc.SetEngineV2Enabled(true)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1", TimeRange: "30m"})

	var deltas []string
	ctx := withChatEventSink(context.Background(), func(event ChatEvent) error {
		if event.Type == ChatEventDelta {
			deltas = append(deltas, event.Text)
		}
		return nil
	})
	result, err := svc.SendMessage(ctx, SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析告警",
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if native.streamCalls == 0 {
		t.Fatal("streaming completer must be used when sink present")
	}
	if len(deltas) == 0 {
		t.Fatal("deltas must be emitted through SSE sink")
	}
	if result.Answer.Summary != "流式结论" {
		t.Fatalf("answer: %q", result.Answer.Summary)
	}
}

func TestEngineV2NonStreamingWithoutSink(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	native := &fakeNativeStreamChatClient{
		fakeNativeChatClient: fakeNativeChatClient{
			fakeChatClient: fakeChatClient{providerID: chat.providerID},
			nativeScript:   []*toolgateway.NativeCompletionResult{{Content: "同步结论"}},
		},
	}
	svc.chat = native
	svc.SetEngineV2Enabled(true)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1", TimeRange: "30m"})

	_, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析告警",
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if native.streamCalls != 0 {
		t.Fatalf("sync path must not use streaming: %d", native.streamCalls)
	}
	if native.nativeCalls == 0 {
		t.Fatal("non-streaming native must still be invoked")
	}
}

func TestEngineV2PartialStreamResultIncomplete(t *testing.T) {
	svc, repo, _, chat, _, _ := newChatTestService(t)
	native := &fakeNativeStreamChatClient{
		fakeNativeChatClient: fakeNativeChatClient{
			fakeChatClient: fakeChatClient{providerID: chat.providerID},
			nativeScript: []*toolgateway.NativeCompletionResult{{
				Content: "半截正文", Partial: true, PartialReason: "output_truncated", Tokens: 9,
			}},
		},
	}
	svc.chat = native
	svc.SetEngineV2Enabled(true)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1", TimeRange: "30m"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析告警",
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if result.Status != chatStatusIncomplete {
		t.Fatalf("partial stream must yield incomplete status: %q", result.Status)
	}
	if !result.Answer.Incomplete || result.Answer.IncompleteReason != "output_truncated" {
		t.Fatalf("incomplete reason wrong: %+v", result.Answer)
	}
	if result.Answer.Summary != "半截正文" {
		t.Fatalf("partial content must be kept: %q", result.Answer.Summary)
	}
}

// failingNativeChatClient 按脚本返回错误，验证 v2 错误分类语义。
type failingNativeChatClient struct {
	fakeChatClient
	err error
}

func (f *failingNativeChatClient) SupportsNativeTools(providerID string) bool {
	return providerID == f.providerID
}

func (f *failingNativeChatClient) CompleteNative(_ context.Context, _ string, _ []toolgateway.NativeMessage, _ []toolgateway.NativeToolSpec) (*toolgateway.NativeCompletionResult, error) {
	return nil, f.err
}

func TestEngineV2AbortedNotDegraded(t *testing.T) {
	// 客户端断开（ABORTED）不是模型失败：不得产出降级回答，
	// generation.Aborted 语义与文本协议一致（§10.17.4 取消不落 assistant）。
	svc, repo, _, chat, _, _ := newChatTestService(t)
	native := &failingNativeChatClient{
		fakeChatClient: fakeChatClient{providerID: chat.providerID},
		err:            apperr.New(apperr.CodeAborted, "client closed the stream"),
	}
	svc.chat = native
	svc.SetEngineV2Enabled(true)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1", TimeRange: "30m"})

	_, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析告警",
	})
	if err == nil || apperr.CodeOf(err) != apperr.CodeAborted {
		t.Fatalf("aborted must propagate as cancellation: %v", err)
	}
	// 不落 assistant 消息。
	for _, msgs := range repo.messages {
		for _, msg := range msgs {
			if msg.Role == "assistant" {
				t.Fatal("aborted turn must not persist assistant message")
			}
		}
	}
}

func TestEngineV2RateLimitedAnswer(t *testing.T) {
	// 429 限流：degraded_reason=provider_rate_limited 且带恢复时间提示（§10.17.7）。
	svc, repo, _, chat, _, _ := newChatTestService(t)
	native := &failingNativeChatClient{
		fakeChatClient: fakeChatClient{providerID: chat.providerID},
		err: apperr.Wrap(&toolgateway.RateLimitError{
			StatusCode: 429, RetryAfter: 90 * time.Second, ResetAfter: 2 * time.Hour,
		}, apperr.CodeUnavailable, "model provider rate limited"),
	}
	svc.chat = native
	svc.SetEngineV2Enabled(true)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1", TimeRange: "30m"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析告警",
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if result.Status != chatStatusDegraded || result.Answer.DegradedReason != chatDegradedRateLimited {
		t.Fatalf("rate limited degradation wrong: status=%q reason=%q", result.Status, result.Answer.DegradedReason)
	}
	if len(result.Answer.Uncertainties) == 0 || !strings.Contains(result.Answer.Uncertainties[0], "限流") {
		t.Fatalf("rate limit hint missing: %+v", result.Answer.Uncertainties)
	}
}

func TestEngineV2ModelFailureClassified(t *testing.T) {
	// 普通模型调用失败：degraded_reason=model_failed（而非 model_unavailable——
	// 后者语义是未配置模型；与文本协议分类口径一致）。
	svc, repo, _, chat, _, _ := newChatTestService(t)
	native := &failingNativeChatClient{
		fakeChatClient: fakeChatClient{providerID: chat.providerID},
		err:            apperr.New(apperr.CodeUnavailable, "connection refused"),
	}
	svc.chat = native
	svc.SetEngineV2Enabled(true)
	seedChatSession(t, repo, "u-1", domain.SessionContext{Page: "alerts", AlertID: "a1", TimeRange: "30m"})

	result, err := svc.SendMessage(context.Background(), SendChatMessageInput{
		UserID: "u-1", SessionID: "s-1", Content: "分析告警",
	})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if result.Answer.DegradedReason != chatDegradedModelFailed {
		t.Fatalf("model failure must classify as model_failed: %q", result.Answer.DegradedReason)
	}
}
