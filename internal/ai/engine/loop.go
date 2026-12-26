package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/toolgateway"
)

// 诊断引擎循环（adr 决策 1/3/4/5）：选场景 -> 意图路由 -> 按证据计划取数 ->
// 原生工具调用 Agent 循环 -> 自由文本最终回答。引擎不认识任何场景名；
// 模型要么调用工具要么输出最终文本，平台不解析 JSON 信封。

// ToolExecutor 执行一次只读工具调用并返回证据化结果。
// 实现由装配层提供，内部必须完成权限校验与数据范围校验——引擎不重复校验。
type ToolExecutor interface {
	// Execute 执行工具调用；返回的结果 Content 回填模型，证据经 EvidenceSink 落库。
	Execute(ctx context.Context, call toolgateway.NativeToolCall) (toolgateway.NativeToolResult, error)
}

// EvidenceSink 记录循环中产生的证据（复用 obs_evidence_ref 账本由实现保证）。
type EvidenceSink interface {
	// Record 落库一条证据；type/subject/status 来自工具规格与执行结果。
	Record(ctx context.Context, ev Evidence) error
}

// ChatCompleter 是引擎消费的最小模型端口（toolgateway.NativeChatClient 的引擎侧投影）。
type ChatCompleter interface {
	SupportsNativeTools(providerID string) bool
	CompleteNative(ctx context.Context, providerID string, messages []toolgateway.NativeMessage, tools []toolgateway.NativeToolSpec) (*toolgateway.NativeCompletionResult, error)
}

// StreamCompleter 是原生协议流式增量的可选能力（3.7c）。
// 引擎经类型断言探测：completer 未实现且 LoopInput.OnDelta 非空时
// 回退非流式调用——流式是体验增强，不构成正确性依赖。
type StreamCompleter interface {
	CompleteNativeStream(ctx context.Context, providerID string, messages []toolgateway.NativeMessage, tools []toolgateway.NativeToolSpec, onDelta toolgateway.ChatModelDelta) (*toolgateway.NativeCompletionResult, error)
}

// LoopInput 是一轮诊断对话的输入。
type LoopInput struct {
	ProviderID   string
	SystemPrompt string
	Question     string
	// Images 是本轮用户附图（data URL 数组，批次 4.1 多模态）：
	// 只附着在本轮 question 消息上；vision 门控在应用层入口已完成
	//（带图且 provider 未开 vision_enabled 的消息在落库前被拒绝）。
	Images []string
	// History 是本轮之前的会话消息（user/assistant 交替，已按历史治理折叠）。
	// 引擎不解析内容，按序插入 system 之后、本轮 question 之前。
	History []toolgateway.NativeMessage
	Subject DiagnosisSubject
	Intent  Intent
	// MaxPromptTokens 是单轮请求消息的输入预算（token 估算值，字节/3 口径与
	// 应用层一致）。<=0 时不裁剪。逐轮裁剪顺序与文本协议同口径：
	// 最旧历史优先 → 最旧工具结果截断；裁到最小仍超限时终止循环，
	// 由生成层按预算耗尽语义如实降级，不发送必败请求。
	MaxPromptTokens int
	// PriorEvidence 是会话内已有证据（含复用判定结果）。
	PriorEvidence []Evidence
	// MaxRounds 是 Agent 循环轮次上限；0 用默认值 4。
	MaxRounds int
	// Now 用于证据新鲜度判定；零值用 time.Now。
	Now time.Time
	// OnDelta 非空时请求逐轮流式增量（3.7c）：completer 支持流式则
	// 逐 token 透传 thinking/answer 增量；不支持时静默回退非流式。
	// 回调返回错误表示客户端断开，循环立即中止。
	OnDelta toolgateway.ChatModelDelta
}

// LoopOutput 是引擎循环的输出。
type LoopOutput struct {
	// FinalText 是模型自由文本最终回答。
	FinalText string
	// ScenarioCode 是本轮命中的场景代码。
	ScenarioCode string
	// ToolRounds 是模型调用轮数（含轮数耗尽后的无工具收尾调用）。
	ToolRounds int
	// ToolExecutionRounds 是实际执行过工具调用的轮数（不含纯文本最终回合）——
	// 与 legacy loop_rounds 审计口径一致：单发回答为 0，每追加一轮取数计 1。
	ToolExecutionRounds int
	// RoundsExhausted 表示轮数耗尽仍未产出最终文本（区别于模型主动空回答）——
	// 生成层据此按 loop_exhausted 语义降级，与时间预算是可区分的审计事实。
	// 收尾调用仍返回工具请求或空文本时也按本标记降级，不再重试。
	RoundsExhausted bool
	// ForcedFinal 表示轮数耗尽后执行过最后一次无工具收尾调用（成功或收尾失败
	// 均记为 true）；写入校验元数据用于统计收尾发生频率。
	ForcedFinal bool
	// EvidenceReused 是复用证据计数（审计 evidence_reused）。
	EvidenceReused int
	// Protocol 是实际使用的协议等级 native/text（审计 tool_protocol）。
	Protocol string
	// PromptTrimDroppedHistory/PromptTrimTruncatedTools 是本轮循环发生的
	// 逐轮裁剪计数（审计 prompt_trimmed 通道）；零值表示未触发裁剪。
	PromptTrimDroppedHistory int
	PromptTrimTruncatedTools int
	// PromptTrimExhausted 表示裁到最小仍超预算而终止循环——
	// 生成层据此按预算耗尽降级，与模型未产出文本区分。
	PromptTrimExhausted bool
	// ToolCallsDeduped/ToolCallsCapped 是本轮循环按 §10.16.2 硬约束
	// 未受理的工具调用计数（轮内重复/超单轮上限），审计可见性口径。
	ToolCallsDeduped int
	ToolCallsCapped  int
	// Facts 是场景推导的确定性事实。
	Facts []Fact
	// RootCause 是场景确定性分类；无法确定时为 nil（决策 4：交给模型推断）。
	RootCause *RootCause
	// Tokens 是本轮循环跨轮累计的模型 token 计数（审计成本口径）。
	Tokens int
	// Partial/PartialReason 表示最终回答为流式中断保留的部分内容——
	// 生成层按 incomplete 语义处理，不按失败降级（与文本协议同口径）。
	Partial       bool
	PartialReason string
}

const defaultMaxRounds = 4

// forcedFinalInstruction 是轮数耗尽后的无工具收尾指令（ops/ai-contract.md §10.16）。
const forcedFinalInstruction = "取数已结束。只基于已有证据回答：确认了什么、怀疑什么、缺什么数据、下一步查什么。没有证据的内容不得写成事实。"

// maxPerRoundToolCalls 是单轮受理的不同 tool_code+params 申请上限（§10.16.2 硬约束）。
const maxPerRoundToolCalls = 4

// canonicalToolArguments 规范化工具参数 JSON，作为轮内去重键的参数部分：
// 反序列化后按 Go map 键序重序列化，键序不同但语义相同的参数视为同一申请；
// 非法 JSON 退化为原始文本比较。
func canonicalToolArguments(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var v any
	if err := json.Unmarshal([]byte(trimmed), &v); err != nil {
		return trimmed
	}
	canonical, err := json.Marshal(v)
	if err != nil {
		return trimmed
	}
	return string(canonical)
}

// toolLoopDenyContent 构造未受理调用的工具结果文本（与应用层观测结果同构）：
// wire 协议要求每个 tool_call 都有对应 tool 消息，被拒绝的调用也如实反馈原因。
func toolLoopDenyContent(name, reason string) string {
	payload := map[string]any{"tool": name, "allowed": false, "reason": reason}
	raw, err := json.Marshal(payload)
	if err != nil {
		return `{"tool":"` + name + `","allowed":false,"reason":"denied"}`
	}
	return string(raw)
}

type loopRoundKey struct{}

// WithLoopRound 在 context 中携带当前工具循环轮次（1 起）；
// 非循环路径（预取/权限校验）无此值，Round 保持 0。
func WithLoopRound(ctx context.Context, round int) context.Context {
	return context.WithValue(ctx, loopRoundKey{}, round)
}

// LoopRoundFrom 读取轮次；未携带时返回 0（非循环执行）。
func LoopRoundFrom(ctx context.Context) int {
	round, _ := ctx.Value(loopRoundKey{}).(int)
	return round
}

// Run 执行一轮诊断引擎循环。阶段 3 骨架范围：
// 仅 native 协议路径；文本协议回退在 executor 落地后接入。
func Run(ctx context.Context, chat ChatCompleter, executor ToolExecutor, sink EvidenceSink, tools []toolgateway.NativeToolSpec, in LoopInput) (*LoopOutput, error) {
	scenario := SelectScenario(in.Subject)
	out := &LoopOutput{Protocol: "native"}
	if scenario != nil {
		out.ScenarioCode = scenario.Code()
	}
	// 复用判定：复用证据以原 evidence_id 进入模型上下文，不重复落库。
	if len(in.PriorEvidence) > 0 {
		now := in.Now
		if now.IsZero() {
			now = time.Now()
		}
		views := make([]ReusableEvidence, 0, len(in.PriorEvidence))
		for _, ev := range in.PriorEvidence {
			views = append(views, ReusableEvidence{EvidenceID: ev.EvidenceID, Type: ev.Type, Status: ev.Status, CollectedAt: time.Unix(ev.CollectedAt, 0)})
		}
		reusable, _ := FilterReusableEvidence(views, now)
		out.EvidenceReused = len(reusable)
	}
	// complete 是单轮补全入口：OnDelta 非空且 completer 支持流式时走
	// 流式增量（3.7c），否则回退非流式——能力探测逐轮一致，不缓存。
	complete := func(ctx context.Context, messages []toolgateway.NativeMessage, tools []toolgateway.NativeToolSpec) (*toolgateway.NativeCompletionResult, error) {
		if in.OnDelta != nil {
			if streamer, ok := chat.(StreamCompleter); ok {
				return streamer.CompleteNativeStream(ctx, in.ProviderID, messages, tools, in.OnDelta)
			}
		}
		return chat.CompleteNative(ctx, in.ProviderID, messages, tools)
	}
	// casual 意图：不参与诊断循环，直接一轮自由对话。
	if in.Intent == IntentCasual {
		result, err := complete(ctx, []toolgateway.NativeMessage{
			{Role: "system", Content: in.SystemPrompt},
			{Role: "user", Content: in.Question, Images: in.Images},
		}, nil)
		if err != nil {
			return nil, err
		}
		out.FinalText = result.Content
		out.Tokens = result.Tokens
		out.Partial = result.Partial
		out.PartialReason = result.PartialReason
		return out, nil
	}
	maxRounds := in.MaxRounds
	if maxRounds <= 0 {
		maxRounds = defaultMaxRounds
	}
	// adr 决策 4 核心闭环：平台事实与确定性分类注入模型上下文，
	// 模型只消费事实做解释，不生产事实。注入发生在循环前，
	// 基于首轮预采证据；循环内补采证据参与输出重推导（生成层）。
	systemPrompt := in.SystemPrompt
	if scenario != nil && len(in.PriorEvidence) > 0 {
		initialFacts := scenario.DeriveFacts(in.PriorEvidence)
		if len(initialFacts) > 0 {
			systemPrompt += factsPromptSection(initialFacts, scenario.Classify(initialFacts, in.PriorEvidence))
		}
	}
	messages := make([]toolgateway.NativeMessage, 0, len(in.History)+2)
	messages = append(messages, toolgateway.NativeMessage{Role: "system", Content: systemPrompt})
	messages = append(messages, in.History...)
	messages = append(messages, toolgateway.NativeMessage{Role: "user", Content: in.Question, Images: in.Images})
	// remainingHistory 跟踪尚未被裁剪丢弃的历史消息数：多轮裁剪后仍按真实剩余
	// 历史区间丢弃，避免重复按初始数量误删当前问题或工具消息。
	remainingHistory := len(in.History)
	for round := 0; round < maxRounds; round++ {
		if in.MaxPromptTokens > 0 {
			var dropped, truncated, exhausted bool
			before := len(messages)
			messages, dropped, truncated, exhausted = trimNativeMessagesToBudget(messages, remainingHistory, in.MaxPromptTokens)
			if dropped {
				remainingHistory -= before - len(messages)
				out.PromptTrimDroppedHistory++
			}
			if truncated {
				out.PromptTrimTruncatedTools++
			}
			if exhausted {
				// 裁到最小仍超预算：不发送必败请求，如实终止——
				// 生成层按预算耗尽降级（与模型未产出文本区分）。
				out.PromptTrimExhausted = true
				break
			}
		}
		result, err := complete(ctx, messages, tools)
		if err != nil {
			return nil, err
		}
		out.ToolRounds = round + 1
		out.Tokens += result.Tokens
		if len(result.ToolCalls) == 0 {
			// adr 决策 4：不再调用工具时普通文本即最终回答。
			out.FinalText = result.Content
			out.Partial = result.Partial
			out.PartialReason = result.PartialReason
			break
		}
		messages = append(messages, toolgateway.NativeMessage{Role: "assistant", Content: result.Content, ToolCalls: result.ToolCalls})
		out.ToolExecutionRounds++
		// §10.16.2 硬约束：轮内相同 tool_code+params 只执行一次；
		// 单轮最多受理 4 个不同申请。未受理的调用不执行，但以 tool 角色
		// 消息如实反馈原因（wire 协议要求每个 tool_call 都有结果消息），
		// 模型据此调整后续申请，不消耗额外纠正轮。
		seen := make(map[string]struct{}, len(result.ToolCalls))
		accepted := 0
		for _, call := range result.ToolCalls {
			key := call.Name + "\x00" + canonicalToolArguments(call.ArgumentsJSON)
			if _, dup := seen[key]; dup {
				out.ToolCallsDeduped++
				messages = append(messages, toolgateway.NativeMessage{Role: "tool", CallID: call.CallID,
					Content: toolLoopDenyContent(call.Name, "duplicate tool call in same round: identical tool_code+params already executed")})
				continue
			}
			seen[key] = struct{}{}
			if accepted >= maxPerRoundToolCalls {
				out.ToolCallsCapped++
				messages = append(messages, toolgateway.NativeMessage{Role: "tool", CallID: call.CallID,
					Content: toolLoopDenyContent(call.Name, "per-round limit of 4 distinct tool calls exceeded")})
				continue
			}
			accepted++
			// 轮次经 context 传递（与应用层 withChatEventSink 同一先例）：
			// 观测集中转换点据此为 ToolCall 标注 round，支撑前端按轮分组时间线。
			toolResult, err := executor.Execute(WithLoopRound(ctx, round+1), call)
			if err != nil {
				toolResult = toolgateway.NativeToolResult{CallID: call.CallID, Content: "tool execution error"}
			}
			messages = append(messages, toolgateway.NativeMessage{Role: "tool", CallID: toolResult.CallID, Content: toolResult.Content})
		}
	}
	// 轮数耗尽后强制收尾（ops/ai-contract.md §10.16）：4 轮取数仍无最终文本时，
	// 再调用模型 1 次；这一次不下发任何工具，并追加收尾指令要求基于已有证据作答。
	// 收尾调用前同样按 prompt 预算裁剪；裁尽仍超限按 prompt_budget_exceeded 降级。
	if strings.TrimSpace(out.FinalText) == "" && !out.PromptTrimExhausted && out.ToolRounds >= maxRounds {
		messages = append(messages, toolgateway.NativeMessage{Role: "user", Content: forcedFinalInstruction})
		if in.MaxPromptTokens > 0 {
			var dropped, truncated, exhausted bool
			before := len(messages)
			messages, dropped, truncated, exhausted = trimNativeMessagesToBudget(messages, remainingHistory, in.MaxPromptTokens)
			if dropped {
				remainingHistory -= before - len(messages)
				out.PromptTrimDroppedHistory++
			}
			if truncated {
				out.PromptTrimTruncatedTools++
			}
			if exhausted {
				out.PromptTrimExhausted = true
			}
		}
		if !out.PromptTrimExhausted {
			out.ForcedFinal = true
			result, err := complete(ctx, messages, nil)
			if err != nil {
				return nil, err
			}
			out.ToolRounds = maxRounds + 1
			out.Tokens += result.Tokens
			if len(result.ToolCalls) > 0 || strings.TrimSpace(result.Content) == "" {
				// 收尾调用返回工具请求或空文本：不再执行工具、不再重试，按轮数耗尽降级。
				out.RoundsExhausted = true
			} else {
				out.FinalText = result.Content
				out.Partial = result.Partial
				out.PartialReason = result.PartialReason
			}
		}
	}
	// 轮数耗尽判定：循环未以最终文本/裁剪耗尽收尾即轮数耗尽——
	// 模型持续申请工具从未收敛，与主动空回答是可区分事实。
	if strings.TrimSpace(out.FinalText) == "" && !out.PromptTrimExhausted && out.ToolRounds >= maxRounds {
		out.RoundsExhausted = true
	}
	// 场景事实推导与确定性分类：基于本轮已落库与复用证据的最小视图。
	if scenario != nil {
		out.Facts = scenario.DeriveFacts(in.PriorEvidence)
		out.RootCause = scenario.Classify(out.Facts, in.PriorEvidence)
	}
	return out, nil
}

// factsPromptSection 把平台事实与确定性分类渲染为 system prompt 附录。
// 措辞明确事实的平台权威性，防止模型重述时漂移或自行生产事实。
func factsPromptSection(facts []Fact, rootCause *RootCause) string {
	var b strings.Builder
	b.WriteString("\n\n平台已确认的确定性事实（必须原样消费，不得 contradict 或另行编造）：\n")
	for i, fact := range facts {
		fmt.Fprintf(&b, "%d. %s\n", i+1, fact.Statement)
	}
	if rootCause != nil {
		b.WriteString("平台确定性根因分类：" + rootCause.Summary + "\n")
	}
	return b.String()
}
