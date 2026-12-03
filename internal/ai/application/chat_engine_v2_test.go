package application

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/toolgateway"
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
