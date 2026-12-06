package replay

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

// 新引擎回放 harness（adr 决策 7：回放评测作为每个阶段的退出条件）。
// 原生协议脚本行约定：
//   - "tool:<name>:<argsJSON>" 表示模型发起一次工具调用；
//   - 其余行原样作为自由文本最终回答（adr 决策 4，不再有 JSON 信封）。
// 同一个样例文件可同时携带 text 协议 script 与 native 协议 script_native，
// 两条引擎路径共用证据夹具与期望断言。

// Invocation 是一次模型调用的记账。
type Invocation struct {
	Turn            int  `json:"turn"`
	Round           int  `json:"round"`
	PromptChars     int  `json:"prompt_chars"`
	ResponseChars   int  `json:"response_chars"`
	ScriptExhausted bool `json:"script_exhausted,omitempty"`
}

// scriptedNativeCompleter 实现 engine.ChatCompleter：按轮次脚本回放原生协议应答。
type scriptedNativeCompleter struct {
	mu          sync.Mutex
	scripts     [][]string
	turnIndex   int
	pos         []int
	invocations []Invocation
}

func newScriptedNativeCompleter(c *Case) *scriptedNativeCompleter {
	scripts := make([][]string, len(c.Turns))
	for i, turn := range c.Turns {
		scripts[i] = append([]string(nil), turn.ScriptNative...)
	}
	return &scriptedNativeCompleter{scripts: scripts, pos: make([]int, len(c.Turns))}
}

func (c *scriptedNativeCompleter) beginTurn(turn int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.turnIndex = turn
}

func (c *scriptedNativeCompleter) SupportsNativeTools(string) bool { return true }

func (c *scriptedNativeCompleter) CompleteNative(_ context.Context, _ string, messages []toolgateway.NativeMessage, _ []toolgateway.NativeToolSpec) (*toolgateway.NativeCompletionResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	turn := c.turnIndex
	if turn >= len(c.scripts) {
		return nil, fmt.Errorf("replay script: no native script for turn %d", turn+1)
	}
	pos := c.pos[turn]
	promptChars := 0
	for _, m := range messages {
		promptChars += len(m.Content)
	}
	inv := Invocation{Turn: turn + 1, Round: pos + 1, PromptChars: promptChars}
	if pos >= len(c.scripts[turn]) {
		inv.ScriptExhausted = true
		c.invocations = append(c.invocations, inv)
		return &toolgateway.NativeCompletionResult{}, nil
	}
	line := c.scripts[turn][pos]
	c.pos[turn]++
	inv.ResponseChars = len(line)
	c.invocations = append(c.invocations, inv)
	if strings.HasPrefix(line, "tool:") {
		rest := strings.TrimPrefix(line, "tool:")
		name, args, _ := strings.Cut(rest, ":")
		return &toolgateway.NativeCompletionResult{
			ToolCalls: []toolgateway.NativeToolCall{{
				CallID:        fmt.Sprintf("call-t%d-r%d", turn+1, pos+1),
				Name:          name,
				ArgumentsJSON: args,
			}},
		}, nil
	}
	return &toolgateway.NativeCompletionResult{Content: line, Tokens: len(line) / 4}, nil
}

func (c *scriptedNativeCompleter) leftover() []int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]int, len(c.scripts))
	for i := range c.scripts {
		out[i] = len(c.scripts[i]) - c.pos[i]
	}
	return out
}

func (c *scriptedNativeCompleter) exhausted() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, inv := range c.invocations {
		if inv.ScriptExhausted {
			return true
		}
	}
	return false
}

func (c *scriptedNativeCompleter) records() []Invocation {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Invocation(nil), c.invocations...)
}

// fixtureEngineToolExecutor 实现 engine.ToolExecutor：按工具名从样例夹具取数，
// 不经过真实采集链路——回放只验证编排行为，证据内容确定性由夹具保证。
type fixtureEngineToolExecutor struct {
	c *Case
}

func (x fixtureEngineToolExecutor) Execute(_ context.Context, call toolgateway.NativeToolCall) (toolgateway.NativeToolResult, error) {
	content, err := x.c.fixtureToolContent(call.Name)
	if err != nil {
		return toolgateway.NativeToolResult{CallID: call.CallID, Content: "tool unavailable: " + err.Error()}, nil
	}
	return toolgateway.NativeToolResult{CallID: call.CallID, Content: content}, nil
}

// fixtureEngineEvidenceSink 记录引擎落库证据供断言审计。
type fixtureEngineEvidenceSink struct {
	recorded []engine.Evidence
}

func (s *fixtureEngineEvidenceSink) Record(_ context.Context, ev engine.Evidence) error {
	s.recorded = append(s.recorded, ev)
	return nil
}
