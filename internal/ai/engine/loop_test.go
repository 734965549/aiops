package engine

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/ai/toolgateway"
)

type fakeCompleter struct {
	responses []*toolgateway.NativeCompletionResult
	calls     int
}

func (f *fakeCompleter) SupportsNativeTools(string) bool { return true }
func (f *fakeCompleter) CompleteNative(_ context.Context, _ string, _ []toolgateway.NativeMessage, _ []toolgateway.NativeToolSpec) (*toolgateway.NativeCompletionResult, error) {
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
	chat := &fakeCompleter{responses: []*toolgateway.NativeCompletionResult{
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c1", Name: "metrics.query"}}},
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c2", Name: "metrics.query"}}},
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c3", Name: "metrics.query"}}},
	}}
	out, err := Run(context.Background(), chat, &fakeExecutor{}, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "q", Intent: IntentRefresh, MaxRounds: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.ToolRounds != 2 {
		t.Fatalf("loop must stop at max rounds: %d", out.ToolRounds)
	}
	if out.FinalText != "" {
		t.Fatalf("exhausted loop has no final text yet: %q", out.FinalText)
	}
}
