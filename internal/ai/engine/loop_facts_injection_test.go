package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/toolgateway"
)

// 带事实产出的场景 stub。
type factScenario struct{ stubScenario }

func (s factScenario) DeriveFacts([]Evidence) []Fact {
	return []Fact{{Kind: "postgres_session", Statement: "会话 10231 状态 idle in transaction"}}
}

func (s factScenario) Classify([]Fact, []Evidence) *RootCause {
	return &RootCause{Code: "idle_in_transaction", Confidence: "high", Summary: "已确认空闲长事务"}
}

// 捕获消息的 completer。
type captureCompleter struct{ captured []toolgateway.NativeMessage }

func (c *captureCompleter) SupportsNativeTools(string) bool { return true }
func (c *captureCompleter) CompleteNative(_ context.Context, _ string, messages []toolgateway.NativeMessage, _ []toolgateway.NativeToolSpec) (*toolgateway.NativeCompletionResult, error) {
	c.captured = append([]toolgateway.NativeMessage{}, messages...)
	return &toolgateway.NativeCompletionResult{Content: "final"}, nil
}

// 决策 4 行为验证：场景事实与分类必须出现在发给模型的 system prompt 中。
func TestLoopInjectsDerivedFactsIntoPrompt(t *testing.T) {
	resetRegistry(t)
	RegisterScenario(factScenario{stubScenario{code: "pglongtx", score: 80}})
	chat := &captureCompleter{}
	_, err := Run(context.Background(), chat, &fakeExecutor{}, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", SystemPrompt: "base prompt", Question: "为什么告警", Intent: IntentRefresh,
		Subject:       DiagnosisSubject{AlertID: "a1"},
		PriorEvidence: []Evidence{{EvidenceID: "ev-1", Type: "postgres_activity", Status: "ok"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(chat.captured) == 0 || chat.captured[0].Role != "system" {
		t.Fatalf("system message must lead: %+v", chat.captured)
	}
	system := chat.captured[0].Content
	if !strings.Contains(system, "会话 10231 状态 idle in transaction") {
		t.Fatalf("derived fact must reach model prompt: %q", system)
	}
	if !strings.Contains(system, "必须原样消费") {
		t.Fatalf("authority wording missing: %q", system)
	}
	if !strings.Contains(system, "已确认空闲长事务") {
		t.Fatalf("root cause classification must be injected: %q", system)
	}
	if !strings.HasPrefix(system, "base prompt") {
		t.Fatalf("caller prompt must be preserved: %q", system)
	}
}

// 无事实产出时不得注入段落（prompt 保持调用方原样）。
func TestLoopNoFactsNoInjection(t *testing.T) {
	resetRegistry(t)
	RegisterScenario(stubScenario{code: "generic", score: 10})
	chat := &captureCompleter{}
	_, err := Run(context.Background(), chat, &fakeExecutor{}, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", SystemPrompt: "base prompt", Question: "q", Intent: IntentRefresh,
		Subject:       DiagnosisSubject{AlertID: "a1"},
		PriorEvidence: []Evidence{{EvidenceID: "ev-1", Type: "x", Status: "ok"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if chat.captured[0].Content != "base prompt" {
		t.Fatalf("no facts must mean no injection: %q", chat.captured[0].Content)
	}
}
