package replay

import (
	"context"
	"fmt"
	"sync"

	"github.com/734965549/aiops/internal/ai/toolgateway"
)

// scriptedChatClient 实现 toolgateway.ChatClient：按样例脚本逐次回放模型应答，
// 不理解工具协议——脚本文本原样返回，由真实引擎负责解析与循环推进。
// 全部调用串行记账，保证多轮多回合间顺序确定、结果可复现。
type scriptedChatClient struct {
	mu        sync.Mutex
	scripts   [][]string // 每轮一个脚本队列
	turnIndex int
	pos       []int // 每轮脚本消费位置
	// invocations 记录每次模型调用的轮次与提示词长度，供结果审计。
	invocations []Invocation
}

// Invocation 是一次模型调用的记账。
type Invocation struct {
	Turn           int    `json:"turn"`
	Round          int    `json:"round"`
	PromptChars    int    `json:"prompt_chars"`
	ResponseChars  int    `json:"response_chars"`
	ScriptExhausted bool  `json:"script_exhausted,omitempty"`
}

func newScriptedChatClient(c *Case) *scriptedChatClient {
	scripts := make([][]string, len(c.Turns))
	for i, turn := range c.Turns {
		scripts[i] = append([]string(nil), turn.Script...)
	}
	return &scriptedChatClient{scripts: scripts, pos: make([]int, len(c.Turns))}
}

// beginTurn 推进到指定轮次；引擎每轮提问前调用。
func (c *scriptedChatClient) beginTurn(turn int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.turnIndex = turn
}

func (c *scriptedChatClient) ChatProviderID() (string, bool) {
	return "replay-scripted", true
}

func (c *scriptedChatClient) Complete(ctx context.Context, providerID, systemPrompt, userPrompt string) (*toolgateway.ChatCompletionResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	turn := c.turnIndex
	if turn >= len(c.scripts) {
		return nil, fmt.Errorf("replay script: no script for turn %d", turn+1)
	}
	pos := c.pos[turn]
	inv := Invocation{Turn: turn + 1, Round: pos + 1, PromptChars: len(userPrompt)}
	if pos >= len(c.scripts[turn]) {
		// 脚本耗尽：返回空内容让引擎走降级路径，检查器据此判不可复现。
		inv.ScriptExhausted = true
		c.invocations = append(c.invocations, inv)
		return &toolgateway.ChatCompletionResult{Content: "", Tokens: 0}, nil
	}
	content := c.scripts[turn][pos]
	c.pos[turn]++
	inv.ResponseChars = len(content)
	c.invocations = append(c.invocations, inv)
	return &toolgateway.ChatCompletionResult{Content: content, Tokens: len(content) / 4}, nil
}

func (c *scriptedChatClient) CompleteStream(ctx context.Context, providerID, systemPrompt, userPrompt string, onDelta toolgateway.ChatModelDelta) (*toolgateway.ChatCompletionResult, error) {
	result, err := c.Complete(ctx, providerID, systemPrompt, userPrompt)
	if err != nil {
		return nil, err
	}
	if onDelta != nil && result.Content != "" {
		if err := onDelta("answer", result.Content); err != nil {
			return result, nil
		}
	}
	return result, nil
}

// leftover 返回各轮未消费的脚本条数（0 表示恰好消费完）。
func (c *scriptedChatClient) leftover() []int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]int, len(c.scripts))
	for i := range c.scripts {
		out[i] = len(c.scripts[i]) - c.pos[i]
	}
	return out
}

// exhausted 返回是否存在脚本耗尽后仍被调用的记录。
func (c *scriptedChatClient) exhausted() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, inv := range c.invocations {
		if inv.ScriptExhausted {
			return true
		}
	}
	return false
}
