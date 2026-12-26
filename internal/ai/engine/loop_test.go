package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/toolgateway"
)

type fakeCompleter struct {
	responses []*toolgateway.NativeCompletionResult
	calls     int
	// messages 记录每次调用的输入消息，供多模态/裁剪等断言。
	messages [][]toolgateway.NativeMessage
	// tools 记录每次调用下发的工具清单，供强制收尾无工具断言。
	tools [][]toolgateway.NativeToolSpec
}

func (f *fakeCompleter) SupportsNativeTools(string) bool { return true }
func (f *fakeCompleter) CompleteNative(_ context.Context, _ string, messages []toolgateway.NativeMessage, tools []toolgateway.NativeToolSpec) (*toolgateway.NativeCompletionResult, error) {
	f.messages = append(f.messages, append([]toolgateway.NativeMessage(nil), messages...))
	f.tools = append(f.tools, append([]toolgateway.NativeToolSpec(nil), tools...))
	if f.calls >= len(f.responses) {
		return &toolgateway.NativeCompletionResult{Content: "final"}, nil
	}
	r := f.responses[f.calls]
	f.calls++
	return r, nil
}

type fakeExecutor struct{ executed []string }

func (f *fakeExecutor) Execute(_ context.Context, call toolgateway.NativeToolCall) (toolgateway.NativeToolResult, error) {
	f.executed = append(f.executed, call.Name)
	return toolgateway.NativeToolResult{CallID: call.CallID, Content: "tool data"}, nil
}

type fakeSink struct{ recorded []Evidence }

func (f *fakeSink) Record(_ context.Context, ev Evidence) error {
	f.recorded = append(f.recorded, ev)
	return nil
}

func TestLoopToolCallThenFinalText(t *testing.T) {
	resetRegistry(t)
	RegisterScenario(stubScenario{code: "generic", score: 10})
	chat := &fakeCompleter{responses: []*toolgateway.NativeCompletionResult{
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c1", Name: "metrics.query", ArgumentsJSON: "{}"}}},
		{Content: "根因是 CPU 饱和"},
	}}
	executor := &fakeExecutor{}
	out, err := Run(context.Background(), chat, executor, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "为什么告警", Intent: IntentRefresh,
		Subject: DiagnosisSubject{AlertID: "a1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.FinalText != "根因是 CPU 饱和" {
		t.Fatalf("final text must come from free content: %q", out.FinalText)
	}
	if len(executor.executed) != 1 || executor.executed[0] != "metrics.query" {
		t.Fatalf("tool must execute once: %+v", executor.executed)
	}
	if out.ScenarioCode != "generic" {
		t.Fatalf("generic scenario must be selected: %s", out.ScenarioCode)
	}
	if out.Protocol != "native" {
		t.Fatalf("protocol must be native: %s", out.Protocol)
	}
}

func TestLoopCasualSkipsTools(t *testing.T) {
	chat := &fakeCompleter{responses: []*toolgateway.NativeCompletionResult{{Content: "你好！"}}}
	executor := &fakeExecutor{}
	out, err := Run(context.Background(), chat, executor, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "你好", Intent: IntentCasual,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.FinalText != "你好！" || len(executor.executed) != 0 {
		t.Fatalf("casual must not execute tools: %+v / %+v", out, executor.executed)
	}
	if out.ToolRounds != 0 {
		t.Fatalf("casual is not agent loop: %d", out.ToolRounds)
	}
}

func TestLoopCountsReusedEvidence(t *testing.T) {
	chat := &fakeCompleter{responses: []*toolgateway.NativeCompletionResult{{Content: "done"}}}
	out, err := Run(context.Background(), chat, &fakeExecutor{}, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "继续分析", Intent: IntentReuse,
		PriorEvidence: []Evidence{
			{EvidenceID: "ev-1", Type: "metrics", Status: "ok"},
			{EvidenceID: "ev-2", Type: "metrics", Status: "error"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.EvidenceReused != 1 {
		t.Fatalf("only ok evidence counts as reused: %d", out.EvidenceReused)
	}
}

func TestLoopRespectsMaxRounds(t *testing.T) {
	// 旧行为断言"恰好 maxRounds 次模型调用"；步骤 6 起轮数耗尽后追加一次
	// 无工具收尾调用：第 3 次仍要求调工具 → 不执行该调用并按 agent_loop_exhausted 降级。
	chat := &fakeCompleter{responses: []*toolgateway.NativeCompletionResult{
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c1", Name: "metrics.query"}}},
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c2", Name: "metrics.query"}}},
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c3", Name: "metrics.query"}}},
	}}
	executor := &fakeExecutor{}
	out, err := Run(context.Background(), chat, executor, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "q", Intent: IntentRefresh, MaxRounds: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.ToolRounds != 3 {
		t.Fatalf("forced final adds one model call after max rounds: %d", out.ToolRounds)
	}
	if !out.ForcedFinal || !out.RoundsExhausted {
		t.Fatalf("forced final returning tool calls must degrade: %+v", out)
	}
	if out.FinalText != "" {
		t.Fatalf("exhausted loop has no final text yet: %q", out.FinalText)
	}
	if len(executor.executed) != 2 {
		t.Fatalf("forced final tool call must not execute: %+v", executor.executed)
	}
	if len(chat.messages) != 3 || len(chat.tools[2]) != 0 {
		t.Fatalf("forced final must be sent without tools: calls=%d tools=%+v", len(chat.messages), chat.tools)
	}
}

func TestLoopForcedFinalReturnsTextAfterFourToolRounds(t *testing.T) {
	resetRegistry(t)
	RegisterScenario(stubScenario{code: "generic", score: 10})
	chat := &fakeCompleter{responses: []*toolgateway.NativeCompletionResult{
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c1", Name: "metrics.query"}}},
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c2", Name: "metrics.query"}}},
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c3", Name: "metrics.query"}}},
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c4", Name: "metrics.query"}}},
		{Content: "确认：CPU 越限；怀疑：瞬时尖峰；缺失：趋势粒度；下一步：查最近 1 小时。"},
	}}
	executor := &fakeExecutor{}
	out, err := Run(context.Background(), chat, executor, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "q", Intent: IntentRefresh,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.FinalText != "确认：CPU 越限；怀疑：瞬时尖峰；缺失：趋势粒度；下一步：查最近 1 小时。" {
		t.Fatalf("final text must come from forced final: %q", out.FinalText)
	}
	if !out.ForcedFinal || out.RoundsExhausted {
		t.Fatalf("forced final success markers wrong: %+v", out)
	}
	if out.ToolRounds != 5 || out.ToolExecutionRounds != 4 {
		t.Fatalf("rounds = %d/%d, want 5 model calls / 4 tool rounds", out.ToolRounds, out.ToolExecutionRounds)
	}
	if len(executor.executed) != 4 {
		t.Fatalf("only four tool rounds may execute: %+v", executor.executed)
	}
	if len(chat.messages) != 5 || len(chat.tools[4]) != 0 {
		t.Fatalf("forced final must be 5th call with no tools: calls=%d tools=%+v", len(chat.messages), chat.tools)
	}
	last := chat.messages[4][len(chat.messages[4])-1]
	if last.Role != "user" || !strings.Contains(last.Content, "取数已结束") {
		t.Fatalf("forced final must append convergence instruction: %+v", last)
	}
}

func TestLoopForcedFinalEmptyTextDegrades(t *testing.T) {
	chat := &fakeCompleter{responses: []*toolgateway.NativeCompletionResult{
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c1", Name: "metrics.query"}}},
		{Content: "   "},
	}}
	out, err := Run(context.Background(), chat, &fakeExecutor{}, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "q", Intent: IntentRefresh, MaxRounds: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.FinalText != "" || !out.RoundsExhausted || !out.ForcedFinal {
		t.Fatalf("empty forced final must degrade without retry: %+v", out)
	}
	if len(chat.messages) != 2 {
		t.Fatalf("no retry after forced final failure: calls=%d", len(chat.messages))
	}
}

func TestLoopForcedFinalTrimsPromptBeforeCall(t *testing.T) {
	chat := &fakeCompleter{responses: []*toolgateway.NativeCompletionResult{
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c1", Name: "metrics.query", ArgumentsJSON: "{}"}}},
		{Content: "最终回答"},
	}}
	executor := &fixedToolExecutor{content: strings.Repeat("数", 900)}
	out, err := Run(context.Background(), chat, executor, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "q", Intent: IntentRefresh, SystemPrompt: "sys",
		MaxRounds: 1, MaxPromptTokens: 200,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.ForcedFinal || out.FinalText != "最终回答" {
		t.Fatalf("forced final result wrong: %+v", out)
	}
	if out.PromptTrimTruncatedTools == 0 {
		t.Fatal("forced final prompt must be trimmed before call")
	}
	if len(chat.messages) != 2 || len(chat.tools[1]) != 0 {
		t.Fatalf("expected 2 calls with empty tools on forced final: messages=%d tools=%+v", len(chat.messages), chat.tools)
	}
	sent := chat.messages[1]
	if estimateNativeTokens(sent) > 200 {
		t.Fatalf("forced final prompt still over budget: %d tokens", estimateNativeTokens(sent))
	}
	foundTruncated := false
	for _, msg := range sent {
		if msg.Role == "tool" && strings.Contains(msg.Content, "[truncated original_bytes=") {
			foundTruncated = true
		}
	}
	if !foundTruncated {
		t.Fatalf("forced final prompt must carry truncated tool content: %+v", sent)
	}
}

func TestLoopForcedFinalPromptTrimExhaustionStopsWithoutCall(t *testing.T) {
	chat := &fakeCompleter{responses: []*toolgateway.NativeCompletionResult{
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c1", Name: "metrics.query", ArgumentsJSON: "{}"}}},
		{Content: "不应调用"},
	}}
	executor := &fixedToolExecutor{content: "data"}
	out, err := Run(context.Background(), chat, executor, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "q", Intent: IntentRefresh, SystemPrompt: strings.Repeat("s", 100),
		MaxRounds: 1, MaxPromptTokens: 90,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.PromptTrimExhausted || out.ForcedFinal || out.RoundsExhausted {
		t.Fatalf("exhausted forced final trim must stop with prompt budget exhausted: %+v", out)
	}
	if len(chat.messages) != 1 {
		t.Fatalf("exhausted forced final must not send doomed request: calls=%d", len(chat.messages))
	}
}

func TestLoopAttachesImagesToUserMessage(t *testing.T) {
	// 批次 4.1：LoopInput.Images 只附着在本轮 user 消息上，system/history 不受影响。
	chat := &fakeCompleter{responses: []*toolgateway.NativeCompletionResult{{Content: "final"}}}
	_, err := Run(context.Background(), chat, &fakeExecutor{}, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "看图分析", Images: []string{"data:image/png;base64,AAA"},
		Intent:  IntentRefresh,
		History: []toolgateway.NativeMessage{{Role: "user", Content: " earlier "}, {Role: "assistant", Content: "earlier-answer"}},
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(chat.messages) == 0 {
		t.Fatal("no completer invocation captured")
	}
	msgs := chat.messages[0]
	var userWithImages *toolgateway.NativeMessage
	for i := range msgs {
		if len(msgs[i].Images) > 0 {
			userWithImages = &msgs[i]
		}
		if msgs[i].Role != "user" && len(msgs[i].Images) > 0 {
			t.Fatalf("non-user message must not carry images: %+v", msgs[i])
		}
	}
	if userWithImages == nil || userWithImages.Content != "看图分析" {
		t.Fatalf("current-turn user message must carry images: %+v", msgs)
	}
	// casual 意图同样附着。
	chat2 := &fakeCompleter{responses: []*toolgateway.NativeCompletionResult{{Content: "final"}}}
	if _, err := Run(context.Background(), chat2, &fakeExecutor{}, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "这是什么", Images: []string{"data:image/png;base64,BBB"}, Intent: IntentCasual,
	}); err != nil {
		t.Fatalf("casual run: %v", err)
	}
	found := false
	for _, m := range chat2.messages[0] {
		if m.Role == "user" && len(m.Images) == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("casual user message must carry images: %+v", chat2.messages[0])
	}
}

func TestLoopDeduplicatesIdenticalCallsWithinRound(t *testing.T) {
	// §10.16.2：轮内相同 tool_code+params 只执行一次；键序不同的同义参数视为同一申请。
	chat := &fakeCompleter{responses: []*toolgateway.NativeCompletionResult{
		{ToolCalls: []toolgateway.NativeToolCall{
			{CallID: "c1", Name: "metrics.query", ArgumentsJSON: `{"a":1,"b":2}`},
			{CallID: "c2", Name: "metrics.query", ArgumentsJSON: `{"b":2,"a":1}`},
		}},
		{Content: "final"},
	}}
	executor := &fakeExecutor{}
	out, err := Run(context.Background(), chat, executor, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "q", Intent: IntentRefresh,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(executor.executed) != 1 {
		t.Fatalf("identical call must execute once: %+v", executor.executed)
	}
	if out.ToolCallsDeduped != 1 {
		t.Fatalf("dedup count must be 1: %d", out.ToolCallsDeduped)
	}
	// 每个 tool_call 都必须有对应 tool 消息（wire 协议完整性）。
	last := chat.messages[len(chat.messages)-1]
	toolMsgs := 0
	for _, m := range last {
		if m.Role == "tool" {
			toolMsgs++
		}
	}
	if toolMsgs != 2 {
		t.Fatalf("every tool_call needs a tool message: %+v", last)
	}
}

func TestLoopCapsDistinctCallsPerRound(t *testing.T) {
	// §10.16.2：单轮最多受理 4 个不同 tool_code+params 申请。
	calls := make([]toolgateway.NativeToolCall, 0, 5)
	for i, name := range []string{"metrics.query", "metrics.query", "metrics.query", "metrics.query", "metrics.query"} {
		calls = append(calls, toolgateway.NativeToolCall{
			CallID: "c" + string(rune('1'+i)), Name: name,
			ArgumentsJSON: `{"metric":"m` + string(rune('1'+i)) + `"}`,
		})
	}
	chat := &fakeCompleter{responses: []*toolgateway.NativeCompletionResult{
		{ToolCalls: calls},
		{Content: "final"},
	}}
	executor := &fakeExecutor{}
	out, err := Run(context.Background(), chat, executor, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "q", Intent: IntentRefresh,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(executor.executed) != 4 {
		t.Fatalf("per-round cap is 4 distinct calls: %+v", executor.executed)
	}
	if out.ToolCallsCapped != 1 {
		t.Fatalf("capped count must be 1: %d", out.ToolCallsCapped)
	}
}

func TestLoopCrossRoundRepeatStillExecutes(t *testing.T) {
	// 批次 4.2 行为差异：跨轮不去重，重复申请再次执行。
	chat := &fakeCompleter{responses: []*toolgateway.NativeCompletionResult{
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c1", Name: "metrics.query", ArgumentsJSON: `{"a":1}`}}},
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c2", Name: "metrics.query", ArgumentsJSON: `{"a":1}`}}},
		{Content: "final"},
	}}
	executor := &fakeExecutor{}
	out, err := Run(context.Background(), chat, executor, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "q", Intent: IntentRefresh,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(executor.executed) != 2 {
		t.Fatalf("cross-round repeat executes again: %+v", executor.executed)
	}
	if out.ToolCallsDeduped != 0 {
		t.Fatalf("no within-round dedup expected: %d", out.ToolCallsDeduped)
	}
}
