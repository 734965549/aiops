package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/toolgateway"
)

// capturingCompleter 记录每轮实际发送的消息（裁剪行为断言依赖）。
type capturingCompleter struct {
	calls    int
	snapshot [][]toolgateway.NativeMessage
}

func (c *capturingCompleter) SupportsNativeTools(string) bool { return true }
func (c *capturingCompleter) CompleteNative(_ context.Context, _ string, messages []toolgateway.NativeMessage, _ []toolgateway.NativeToolSpec) (*toolgateway.NativeCompletionResult, error) {
	c.calls++
	cp := append([]toolgateway.NativeMessage(nil), messages...)
	c.snapshot = append(c.snapshot, cp)
	return &toolgateway.NativeCompletionResult{Content: "最终回答"}, nil
}

func TestTrimDropsOldestHistoryFirst(t *testing.T) {
	resetRegistry(t)
	RegisterScenario(stubScenario{code: "generic", score: 10})
	chat := &capturingCompleter{}
	big := strings.Repeat("历", 300) // 300 字节/条
	history := []toolgateway.NativeMessage{
		{Role: "user", Content: big}, {Role: "assistant", Content: big},
		{Role: "user", Content: big}, {Role: "assistant", Content: big},
	}
	// 预算允许 system+question+约 2 条历史：4 条历史应裁到 2 条以内。
	out, err := Run(context.Background(), chat, &fakeExecutor{}, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "问题", Intent: IntentRefresh, History: history,
		SystemPrompt: "sys", MaxPromptTokens: 230,
		Subject: DiagnosisSubject{AlertID: "a1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.PromptTrimDroppedHistory == 0 {
		t.Fatal("over-budget history must be dropped")
	}
	if len(chat.snapshot) != 1 {
		t.Fatalf("expect one round, got %d", len(chat.snapshot))
	}
	sent := chat.snapshot[0]
	// system(1) + 剩余历史 + question(1)：总条数必须少于初始 6 条。
	if len(sent) >= 6 {
		t.Fatalf("history must shrink before sending, got %d messages", len(sent))
	}
	if sent[0].Role != "system" {
		t.Fatal("system message must never be dropped")
	}
}

func TestTrimTruncatesToolContentPreservingPairing(t *testing.T) {
	resetRegistry(t)
	RegisterScenario(stubScenario{code: "generic", score: 10})
	bigToolData := strings.Repeat("数", 900)
	executor := &fixedToolExecutor{content: bigToolData}
	chat := &scriptedCapture{responses: []*toolgateway.NativeCompletionResult{
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c1", Name: "metrics.query", ArgumentsJSON: "{}"}}},
		{Content: "最终"},
	}}
	out, err := Run(context.Background(), chat, executor, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "问题", Intent: IntentRefresh,
		SystemPrompt: "sys", MaxPromptTokens: 150,
		Subject: DiagnosisSubject{AlertID: "a1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.PromptTrimTruncatedTools == 0 {
		t.Fatal("oversized tool content must be truncated")
	}
	// 第二轮消息：配对完整——assistant(tool_calls) 与 tool 消息都在，只截内容。
	round2 := chat.snapshot[1]
	var hasAssistantCalls, hasTool bool
	for _, message := range round2 {
		if message.Role == "assistant" && len(message.ToolCalls) > 0 {
			hasAssistantCalls = true
		}
		if message.Role == "tool" {
			hasTool = true
			if !strings.Contains(message.Content, "[truncated original_bytes=") {
				t.Fatal("tool content must carry honest truncation marker")
			}
		}
	}
	if !hasAssistantCalls || !hasTool {
		t.Fatal("tool call pairing must survive trimming")
	}
}

func TestTrimExhaustionStopsWithoutModelCall(t *testing.T) {
	resetRegistry(t)
	RegisterScenario(stubScenario{code: "generic", score: 10})
	chat := &capturingCompleter{}
	out, err := Run(context.Background(), chat, &fakeExecutor{}, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: strings.Repeat("问", 300), Intent: IntentRefresh,
		SystemPrompt: strings.Repeat("系", 300), MaxPromptTokens: 10,
		Subject: DiagnosisSubject{AlertID: "a1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.PromptTrimExhausted {
		t.Fatal("minimal-still-over-budget must mark exhaustion")
	}
	if chat.calls != 0 {
		t.Fatalf("exhausted loop must not send doomed request, got %d calls", chat.calls)
	}
	if out.FinalText != "" {
		t.Fatal("exhausted loop must not fabricate final text")
	}
}

func TestTrimUntouchedUnderBudget(t *testing.T) {
	resetRegistry(t)
	RegisterScenario(stubScenario{code: "generic", score: 10})
	chat := &capturingCompleter{}
	out, err := Run(context.Background(), chat, &fakeExecutor{}, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "问题", Intent: IntentRefresh,
		SystemPrompt: "sys", MaxPromptTokens: 32000,
		Subject: DiagnosisSubject{AlertID: "a1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.PromptTrimDroppedHistory != 0 || out.PromptTrimTruncatedTools != 0 || out.PromptTrimExhausted {
		t.Fatal("under-budget run must not trim anything")
	}
}

// fixedToolExecutor 返回固定大体积工具结果。
type fixedToolExecutor struct{ content string }

func (f *fixedToolExecutor) Execute(_ context.Context, call toolgateway.NativeToolCall) (toolgateway.NativeToolResult, error) {
	return toolgateway.NativeToolResult{CallID: call.CallID, Content: f.content}, nil
}

// scriptedCapture 按脚本响应并捕获消息。
type scriptedCapture struct {
	responses []*toolgateway.NativeCompletionResult
	calls     int
	snapshot  [][]toolgateway.NativeMessage
}

func (s *scriptedCapture) SupportsNativeTools(string) bool { return true }
func (s *scriptedCapture) CompleteNative(_ context.Context, _ string, messages []toolgateway.NativeMessage, _ []toolgateway.NativeToolSpec) (*toolgateway.NativeCompletionResult, error) {
	s.snapshot = append(s.snapshot, append([]toolgateway.NativeMessage(nil), messages...))
	if s.calls >= len(s.responses) {
		return &toolgateway.NativeCompletionResult{Content: "final"}, nil
	}
	r := s.responses[s.calls]
	s.calls++
	return r, nil
}
