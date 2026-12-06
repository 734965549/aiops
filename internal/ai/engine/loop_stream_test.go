package engine

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/ai/toolgateway"
)

// fakeStreamCompleter 同时实现流式与非流式端口，记录流式调用与 delta 透传。
type fakeStreamCompleter struct {
	fakeCompleter
	streamCalls int
	onDelta     toolgateway.ChatModelDelta
}

func (f *fakeStreamCompleter) CompleteNativeStream(_ context.Context, _ string, _ []toolgateway.NativeMessage, _ []toolgateway.NativeToolSpec, onDelta toolgateway.ChatModelDelta) (*toolgateway.NativeCompletionResult, error) {
	f.streamCalls++
	f.onDelta = onDelta
	if f.calls >= len(f.responses) {
		return &toolgateway.NativeCompletionResult{Content: "final"}, nil
	}
	r := f.responses[f.calls]
	f.calls++
	if onDelta != nil && r.Content != "" {
		// 模拟流式增量：正文分两段回调。
		if err := onDelta("answer", r.Content); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func TestLoopUsesStreamingWhenDeltaProvided(t *testing.T) {
	chat := &fakeStreamCompleter{fakeCompleter: fakeCompleter{responses: []*toolgateway.NativeCompletionResult{
		{Content: "流式回答", Tokens: 30},
	}}}
	var deltas []string
	out, err := Run(context.Background(), chat, &fakeExecutor{}, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "q", Intent: IntentRefresh,
		OnDelta: func(_, text string) error {
			deltas = append(deltas, text)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if chat.streamCalls != 1 {
		t.Fatalf("streaming completer must be used: %d", chat.streamCalls)
	}
	if len(deltas) != 1 || deltas[0] != "流式回答" {
		t.Fatalf("deltas must pass through: %+v", deltas)
	}
	if out.FinalText != "流式回答" || out.Tokens != 30 {
		t.Fatalf("unexpected output: %+v", out)
	}
}

func TestLoopFallsBackToNonStreamingWithoutCapability(t *testing.T) {
	// fakeCompleter 不实现 StreamCompleter：OnDelta 非空也必须静默回退非流式。
	chat := &fakeCompleter{responses: []*toolgateway.NativeCompletionResult{{Content: "非流式回答"}}}
	out, err := Run(context.Background(), chat, &fakeExecutor{}, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "q", Intent: IntentRefresh,
		OnDelta:    func(_, _ string) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.FinalText != "非流式回答" {
		t.Fatalf("non-streaming fallback must still answer: %q", out.FinalText)
	}
}

func TestLoopPropagatesPartialResult(t *testing.T) {
	chat := &fakeStreamCompleter{fakeCompleter: fakeCompleter{responses: []*toolgateway.NativeCompletionResult{
		{Content: "半截回答", Partial: true, PartialReason: "stream_idle_timeout", Tokens: 12},
	}}}
	out, err := Run(context.Background(), chat, &fakeExecutor{}, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "q", Intent: IntentRefresh,
		OnDelta:    func(_, _ string) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Partial || out.PartialReason != "stream_idle_timeout" {
		t.Fatalf("partial must propagate: %+v", out)
	}
	if out.FinalText != "半截回答" || out.Tokens != 12 {
		t.Fatalf("partial content must be kept: %+v", out)
	}
}

func TestLoopAggregatesTokensAcrossRounds(t *testing.T) {
	chat := &fakeCompleter{responses: []*toolgateway.NativeCompletionResult{
		{ToolCalls: []toolgateway.NativeToolCall{{CallID: "c1", Name: "metrics.query"}}, Tokens: 40},
		{Content: "final", Tokens: 25},
	}}
	out, err := Run(context.Background(), chat, &fakeExecutor{}, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "q", Intent: IntentRefresh,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.Tokens != 65 {
		t.Fatalf("tokens must aggregate across rounds: %d", out.Tokens)
	}
}

func TestLoopCasualStreamingPropagatesPartial(t *testing.T) {
	chat := &fakeStreamCompleter{fakeCompleter: fakeCompleter{responses: []*toolgateway.NativeCompletionResult{
		{Content: "你好半", Partial: true, PartialReason: "output_truncated", Tokens: 5},
	}}}
	out, err := Run(context.Background(), chat, &fakeExecutor{}, &fakeSink{}, nil, LoopInput{
		ProviderID: "p1", Question: "你好", Intent: IntentCasual,
		OnDelta:    func(_, _ string) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if chat.streamCalls != 1 || !out.Partial || out.PartialReason != "output_truncated" || out.Tokens != 5 {
		t.Fatalf("casual streaming partial wrong: %+v stream=%d", out, chat.streamCalls)
	}
}
