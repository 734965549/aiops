package main

// mock ↔ 平台 wire 端到端集成测试：真实 mock HTTP 服务 + 平台 type-b native
// 执行器 + 引擎循环。本地即可验证 e2e-ai-*.ps1 依赖的协议闭环，
// 不需要 Docker compose 环境。

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

type loopTestExecutor struct {
	executed []string
}

func (x *loopTestExecutor) Execute(_ context.Context, call toolgateway.NativeToolCall) (toolgateway.NativeToolResult, error) {
	x.executed = append(x.executed, call.Name)
	return toolgateway.NativeToolResult{CallID: call.CallID, Content: `{"tool":"` + call.Name + `","allowed":true,"data":{"evidence_id":"ev-test"}}`}, nil
}

type loopTestSink struct{}

func (loopTestSink) Record(context.Context, engine.Evidence) error { return nil }

func setupMockBackedRegistry(t *testing.T) (*toolgateway.ProviderRegistry, *httptest.Server) {
	t.Helper()
	slow := time.Millisecond
	srv := httptest.NewServer(newMockMux(&scenarioState{seen: map[string]int{}}, &slow))
	registry := toolgateway.NewProviderRegistryWithPolicy(toolgateway.OutboundPolicy{AllowLoopback: true})
	registry.RegisterExecutor(toolgateway.NewChatCompletionExecutor(toolgateway.ProviderTypeB, "/chat/completions"))
	if err := registry.UpsertProvider(toolgateway.ProviderConfig{
		ID: "mock", Type: toolgateway.ProviderTypeB, BaseURL: srv.URL + "/v1",
		Model: "e2e-mock-model", APIKey: "e2e-mock-key", Enabled: true,
	}); err != nil {
		t.Fatalf("upsert provider: %v", err)
	}
	t.Cleanup(srv.Close)
	return registry, srv
}

func engineLoopQuestion(marker string) string {
	// 与服务端 user prompt 同形：question 嵌在 JSON 包装体里。
	return `{"question":"请分析。` + marker + `","context":{},"observations":[]}`
}

func TestEngineLoopWithRealMockToolRoundTrip(t *testing.T) {
	registry, _ := setupMockBackedRegistry(t)
	if !registry.SupportsNativeTools("mock") {
		t.Fatal("type b executor must report native support")
	}
	executor := &loopTestExecutor{}
	out, err := engine.Run(context.Background(), registry, executor, loopTestSink{},
		[]toolgateway.NativeToolSpec{{Name: "alarm.analyze"}, {Name: "metrics.query"}}, engine.LoopInput{
			ProviderID: "mock",
			Question:   engineLoopQuestion("MOCK_TOOL_LOOP"),
			Intent:     engine.IntentRefresh,
		})
	if err != nil {
		t.Fatalf("engine run: %v", err)
	}
	// MOCK_TOOL_LOOP：首轮两个工具调用经真实 wire 执行，第二轮自由文本收敛。
	if len(executor.executed) != 2 || executor.executed[0] != "alarm.analyze" || executor.executed[1] != "metrics.query" {
		t.Fatalf("tools must execute through native wire: %+v", executor.executed)
	}
	if out.FinalText != chatAnswerText {
		t.Fatalf("final text must be free text answer: %q", out.FinalText)
	}
	if out.ToolExecutionRounds != 1 {
		t.Fatalf("tool execution rounds: %d", out.ToolExecutionRounds)
	}
	if strings.Contains(out.FinalText, "tool_requests") || strings.Contains(out.FinalText, `{"summary"`) {
		t.Fatalf("final text must not be a JSON envelope: %q", out.FinalText)
	}
}

func TestEngineLoopDenyScenarioStopsAfterAnswer(t *testing.T) {
	registry, _ := setupMockBackedRegistry(t)
	executor := &loopTestExecutor{}
	out, err := engine.Run(context.Background(), registry, executor, loopTestSink{}, nil, engine.LoopInput{
		ProviderID: "mock",
		Question:   engineLoopQuestion("MOCK_TOOL_DENY"),
		Intent:     engine.IntentRefresh,
	})
	if err != nil {
		t.Fatalf("engine run: %v", err)
	}
	// mock 申请 execution.tasks.propose——引擎本身不校验白名单（应用层桥接负责），
	// 此处执行器照样执行一轮，第二轮 mock 看到 tool 消息即收敛。
	if out.ToolExecutionRounds != 1 {
		t.Fatalf("deny scenario must converge after one round: %d", out.ToolExecutionRounds)
	}
	if out.FinalText == "" {
		t.Fatal("deny scenario must produce final text")
	}
}

func TestEngineLoopInfiniteExhaustsRounds(t *testing.T) {
	registry, _ := setupMockBackedRegistry(t)
	executor := &loopTestExecutor{}
	out, err := engine.Run(context.Background(), registry, executor, loopTestSink{}, nil, engine.LoopInput{
		ProviderID: "mock",
		Question:   engineLoopQuestion("MOCK_TOOL_INFINITE"),
		Intent:     engine.IntentRefresh,
	})
	if err != nil {
		t.Fatalf("engine run: %v", err)
	}
	if !out.RoundsExhausted || !out.ForcedFinal {
		t.Fatalf("infinite scenario must exhaust rounds after forced final: %+v", out)
	}
	if out.ToolExecutionRounds != 4 || out.ToolRounds != 5 {
		t.Fatalf("expected 4 tool rounds + 1 forced final, got execution=%d total=%d", out.ToolExecutionRounds, out.ToolRounds)
	}
	// 首轮 alarm.analyze + 后续 3 轮 metrics.query。
	if len(executor.executed) != 4 || executor.executed[0] != "alarm.analyze" {
		t.Fatalf("execution sequence wrong: %+v", executor.executed)
	}
}

func TestEngineLoopStreamingWithRealMock(t *testing.T) {
	registry, _ := setupMockBackedRegistry(t)
	executor := &loopTestExecutor{}
	var deltas []string
	out, err := engine.Run(context.Background(), registry, executor, loopTestSink{}, nil, engine.LoopInput{
		ProviderID: "mock",
		Question:   engineLoopQuestion("MOCK_TOOL_LOOP"),
		Intent:     engine.IntentRefresh,
		OnDelta: func(phase, text string) error {
			deltas = append(deltas, phase+":"+text)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("streaming engine run: %v", err)
	}
	if out.FinalText != chatAnswerText {
		t.Fatalf("streaming final text: %q", out.FinalText)
	}
	// 流式路径：工具回合的分片经 index 重组后照常执行。
	if len(executor.executed) != 2 {
		t.Fatalf("streaming tool calls must reassemble and execute: %+v", executor.executed)
	}
	if len(deltas) == 0 {
		t.Fatal("streaming deltas must reach the callback")
	}
}
