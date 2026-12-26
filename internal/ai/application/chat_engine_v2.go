package application

import (
	"context"
	"errors"
	"strings"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/toolgateway"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// 生成路径（批次 4.2 起 v2 是唯一内核）：外层编排（会话/幂等/采集/收尾/审计）
// 与内核解耦——意图路由 + 原生工具循环 + 自由文本回答。
// 图片输入自批次 4.1 起由 native 多模态承载（vision 门控在消息入口）。

// generateWithEngineV2 是与 generateWithLoop 平行的生成内核。
// 共享同一 chatContextData：预取证据已在其中，桥接执行器继续向其追加观测，
// 收尾阶段的信封校验/审计/关联链路与旧引擎完全一致（决策 2 单一证据账本）。
func (s *ChatService) generateWithEngineV2(ctx context.Context, providerID, userID, question string, session *domain.Session, history []ChatHistoryMessage, data *chatContextData, images []string) chatGeneration {
	evidence := observationEvidenceLines(*data)
	native, ok := s.chat.(toolgateway.NativeChatClient)
	if !ok {
		return chatGeneration{
			Answer: degradedChatAnswer(chatDegradedModelUnavailable, evidence), Status: chatStatusDegraded,
			Validation: map[string]any{"engine": "v2", "tool_protocol": "native"},
		}
	}
	systemPrompt := chatSystemPrompt
	if data.ConversationMode == chatConversationModeCasual {
		systemPrompt = chatCasualSystemPrompt
	} else if appendix := strings.TrimSpace(data.KnowledgeAppendix); appendix != "" {
		systemPrompt = chatSystemPrompt + "\n\n" + appendix
	}
	// 批次 N4d：知识库人工文档摘要注入段独立于知识沉淀条目追加；
	// 摘要级注入控制体积，draft/archived 永不进入（检索端口只返 published）。
	if docAppendix := strings.TrimSpace(data.KnowledgeDocAppendix); docAppendix != "" &&
		data.ConversationMode != chatConversationModeCasual {
		systemPrompt += "\n\n" + docAppendix
	}
	// 批次 L5h：执行计划提议说明段——仅提议端口装配（配置开关）且非闲聊时追加。
	if data.ConversationMode != chatConversationModeCasual && s.executionProposeEnabled() {
		systemPrompt += chatPromptSectionBreak + chatExecutionProposePromptSection
	}
	// 场景提示词附加段：引擎按场景包注入（决策 1：领域规则进场景包）。
	// 闲聊模式例外——casual 是服务端强约束的纯答疑表达层，
	// 注入诊断场景知识与「不包装成诊断报告」的语义直接冲突（3.7b 场景激活后暴露）。
	subject := engineSubjectFromContext(session, data)
	if data.ConversationMode != chatConversationModeCasual {
		if scenario := engine.SelectScenario(subject); scenario != nil {
			if appendix := strings.TrimSpace(scenario.PromptAppendix()); appendix != "" {
				systemPrompt += "\n\n" + appendix
			}
		}
	}
	// 历史治理与旧引擎一致：loadHistory 已完成降级剔除与重复折叠；
	// native 协议下历史作为正式消息而非文本嵌入。
	nativeHistory := make([]toolgateway.NativeMessage, 0, len(history))
	for _, item := range history {
		role := "user"
		if item.Role == "assistant" {
			role = "assistant"
		}
		nativeHistory = append(nativeHistory, toolgateway.NativeMessage{Role: role, Content: item.Content})
	}
	// 本轮 user 内容复用文本协议的组装器，但排除历史（原生消息承载）——
	// 上下文、告警快照与预取观测的呈现口径两引擎一致。
	if !data.AnalysisWindow.Valid() {
		data.AnalysisWindow = resolveAnalysisWindowFor(session.Context, question, data.Alert, s.now(), s.timezone)
	}
	prompt, _, _ := buildChatUserPromptWithBudget(ChatPromptInput{
		Question: question, Context: session.Context, TimeRange: session.Context.TimeRange,
		AnalysisWindow: data.AnalysisWindow, SubjectResolution: data.SubjectResolution,
		Now:   s.now().Unix(),
		Alert:          alertSnapshotForModel(data), Observations: data.Observations,
		Memory: memoryPromptCases(data.Memories),
		Mode:   data.ConversationMode,
	}, 0, 0)
	// 证据复用视图：会话内已有信封（含本轮预取）参与 reuse 计数与新鲜度判定。
	// payload 原样透传：信封是权威载体（决策 2），场景按类型断言消费。
	prior := engineEvidenceFromContext(data)
	intent := data.Intent
	if intent == "" {
		intent = engine.RouteIntent(engine.RouteInput{
			FirstTurn: len(history) == 0, Question: question, HasEvidence: len(prior) > 0,
		})
	}
	// 回合预算与旧引擎同口径：context 截断即循环终止。
	budget := s.turnBudget
	if budget <= 0 {
		budget = chatDefaultTurnBudget
	}
	inputBudget, outputTokens := s.promptBudgetFor(providerID)
	// 审计连续性：prompt 遥测字段（估算/输入预算/输出上限）在 v2 同源填充——
	// 估算口径与引擎一致（字节/3），逐轮裁剪的真实估算以引擎 trim 计数旁证。
	data.PromptTokenBudget = inputBudget
	data.PromptOutputTokens = outputTokens
	if data.PromptTokenEstimate == 0 {
		data.PromptTokenEstimate = len(prompt) / 3
	}
	runCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	executor := &engineToolExecutor{svc: s, userID: userID, session: session, data: data}
	// 3.7c 流式增量：存在 SSE sink 时透传模型增量回调（thinking/answer 阶段
	// 语义与文本协议一致）；底层不支持流式时引擎自动回退非流式。
	var onDelta toolgateway.ChatModelDelta
	if _, streaming := ctx.Value(ChatEventSinkKey{}).(ChatEventSink); streaming {
		onDelta = func(phase, text string) error {
			return emitChatModelDelta(ctx, phase, text)
		}
	}
	out, err := engine.Run(runCtx, nativeEngineCompleter(native, providerID),
		executor, engineEvidenceSink{}, s.nativeToolSpecs(), engine.LoopInput{
			ProviderID: providerID, SystemPrompt: systemPrompt, Question: prompt,
			Images:  images,
			History: nativeHistory, Subject: subject, Intent: intent, PriorEvidence: prior,
			// 3.7c：逐轮裁剪预算与文本协议同源——provider 窗口感知。
			MaxPromptTokens: inputBudget,
			OnDelta:         onDelta,
		})
	if err != nil {
		// 客户端断开（流式写入失败/ctx 取消）不是模型失败——
		// 与文本协议同口径：调用方按取消语义处理，不落 assistant 消息（§10.17.4）。
		if apperr.CodeOf(err) == apperr.CodeAborted {
			return chatGeneration{Aborted: true, ProviderID: providerID}
		}
		logger.From(ctx).Warn("ai engine v2 run failed",
			logger.String("provider_id", providerID), logger.Error(err))
		// 回合时间预算耗尽（runCtx 到期而请求 ctx 存活）与模型失败是可区分审计事实——
		// 与 legacy turn_budget_exceeded 同码，观察期降级率按 reason 分布可比。
		if runCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
			return chatGeneration{
				Answer: degradedChatAnswer(chatDegradedTurnBudgetExceeded, evidence),
				Status: chatStatusDegraded, ProviderID: providerID,
				Validation: map[string]any{
					"engine": "v2", "tool_protocol": "native", "intent": string(intent),
				},
			}
		}
		var rateErr *toolgateway.RateLimitError
		if errors.As(err, &rateErr) {
			return chatGeneration{
				Answer: rateLimitedChatAnswer(rateErr, evidence),
				Status: chatStatusDegraded, ProviderID: providerID,
				Validation: map[string]any{
					"engine": "v2", "tool_protocol": "native", "intent": string(intent),
				},
			}
		}
		return chatGeneration{
			Answer: degradedChatAnswerWithDetail(chatDegradedModelFailed, evidence, sanitizeModelErrorDetail(err)),
			Status: chatStatusDegraded, ProviderID: providerID,
			Validation: map[string]any{
				"engine": "v2", "tool_protocol": "native", "intent": string(intent),
			},
		}
	}
	data.LoopRounds = out.ToolExecutionRounds
	// 时序修正：循环内工具补采的证据在桥接共享上下文中后到达，
	// 不参与 loop 内部基于输入快照的推导——此处按最新信封集重推导，
	// 保证平台事实覆盖本轮全部已落证据（决策 4）。
	if scenario := engine.SelectScenario(subject); scenario != nil {
		latest := engineEvidenceFromContext(data)
		out.Facts = scenario.DeriveFacts(latest)
		out.RootCause = scenario.Classify(out.Facts, latest)
	}
	answer := ChatAnswer{Summary: out.FinalText}
	if strings.TrimSpace(out.FinalText) == "" {
		// 预算耗尽或模型未产出最终文本：按不完整回答语义处理，保留已获证据。
		// 流式中断且未聚合到任何正文（仅 thinking 增量后断开）按中断原因降级，
		// 与预算耗尽是可区分的审计事实。
		// 空文本原因精确分类（审计连续性，与 legacy 同码）：
		// 输入预算裁到最小仍超限 / 轮数耗尽未收敛 / 模型主动空回答三者可区分。
		degradeReason := chatDegradedOutputInvalid
		if out.Partial {
			degradeReason = chatDegradedStreamInterrupted
		}
		if out.PromptTrimExhausted {
			degradeReason = chatDegradedPromptBudgetExceeded
		}
		if out.RoundsExhausted {
			degradeReason = chatDegradedLoopExhausted
		}
		answer = degradedChatAnswer(degradeReason, evidence)
		answer.DegradedReason = degradeReason
		validation := map[string]any{
			"engine": "v2", "tool_protocol": "native", "intent": string(intent),
			"scenario": out.ScenarioCode,
		}
		addEvidenceReuseValidation(validation, data)
		if out.ForcedFinal {
			// 轮数耗尽后已执行无工具收尾调用（收尾成功/仍失败均记录），供频率统计。
			validation["forced_final"] = true
		}
		if out.PromptTrimExhausted {
			// 3.7c：裁到最小仍超输入预算与模型未产出文本是可区分的审计事实。
			validation["prompt_trim_exhausted"] = true
		}
		return chatGeneration{
			Answer: answer, Status: chatStatusDegraded, ProviderID: providerID, Tokens: out.Tokens,
			Validation: validation,
		}
	}
	gen := chatGeneration{
		Answer: answer, Status: chatStatusOK, ProviderID: providerID, Tokens: out.Tokens,
		EngineFacts: out.Facts, EngineRootCause: out.RootCause, EngineScenario: out.ScenarioCode,
		Validation: map[string]any{
			"tool_protocol":   out.Protocol,
			"evidence_reused": out.EvidenceReused,
			"engine":          "v2",
			"intent":          string(intent),
			"scenario":        out.ScenarioCode,
		},
	}
	addEvidenceReuseValidation(gen.Validation, data)
	if out.ForcedFinal {
		gen.Validation["forced_final"] = true
	}
	if out.Partial {
		// 3.7c：流式中断保留的部分回答按 incomplete 语义返回——
		// 用户可见已生成的半截正文，不按失败降级（与文本协议同口径）。
		gen.Answer.Incomplete = true
		gen.Answer.IncompleteReason = strings.TrimSpace(out.PartialReason)
		if gen.Answer.IncompleteReason == "" {
			gen.Answer.IncompleteReason = chatDegradedStreamInterrupted
		}
		gen.Status = chatStatusIncomplete
	}
	if out.PromptTrimDroppedHistory > 0 {
		gen.Validation["prompt_trim_dropped_history"] = out.PromptTrimDroppedHistory
	}
	if out.PromptTrimTruncatedTools > 0 {
		gen.Validation["prompt_trim_truncated_tools"] = out.PromptTrimTruncatedTools
	}
	// §10.16.2 硬约束的审计可见性：轮内去重/单轮上限未受理计数。
	if out.ToolCallsDeduped > 0 {
		gen.Validation["tool_calls_deduped"] = out.ToolCallsDeduped
	}
	if out.ToolCallsCapped > 0 {
		gen.Validation["tool_calls_capped"] = out.ToolCallsCapped
	}
	return gen
}

func addEvidenceReuseValidation(validation map[string]any, data *chatContextData) {
	if validation == nil || data == nil {
		return
	}
	if data.EvidenceReuseSkipped > 0 {
		validation["evidence_reuse_skipped"] = data.EvidenceReuseSkipped
	}
	if data.EvidenceReuseFallback != "" {
		validation["evidence_reuse_fallback"] = data.EvidenceReuseFallback
	}
}

// nativeCompleterAdapter 把 toolgateway.NativeChatClient 适配为 engine.ChatCompleter。
// 两者签名一致；适配层存在的意义是隔离 engine 对 toolgateway 具体类型的依赖方向。
type nativeCompleterAdapter struct {
	client     toolgateway.NativeChatClient
	providerID string
}

func (a *nativeCompleterAdapter) SupportsNativeTools(string) bool {
	return a.client.SupportsNativeTools(a.providerID)
}

func (a *nativeCompleterAdapter) CompleteNative(ctx context.Context, providerID string, messages []toolgateway.NativeMessage, tools []toolgateway.NativeToolSpec) (*toolgateway.NativeCompletionResult, error) {
	return a.client.CompleteNative(ctx, providerID, messages, tools)
}

// nativeStreamingCompleterAdapter 在底层客户端实现 NativeChatStreamClient 时
// 额外暴露 engine.StreamCompleter 能力（3.7c）。可选接口以类型分离探测：
// 引擎对适配器做 StreamCompleter 断言，只有本类型断言成功——
// 不支持流式的底层客户端走 plain adapter，自动回退非流式，不产生错误路径。
type nativeStreamingCompleterAdapter struct {
	nativeCompleterAdapter
	streamer toolgateway.NativeChatStreamClient
}

func (a *nativeStreamingCompleterAdapter) CompleteNativeStream(ctx context.Context, providerID string, messages []toolgateway.NativeMessage, tools []toolgateway.NativeToolSpec, onDelta toolgateway.ChatModelDelta) (*toolgateway.NativeCompletionResult, error) {
	return a.streamer.CompleteNativeStream(ctx, providerID, messages, tools, onDelta)
}

// nativeEngineCompleter 按底层客户端能力构造引擎适配器：
// 支持流式时返回带 StreamCompleter 能力的适配器，否则返回 plain 适配器。
func nativeEngineCompleter(client toolgateway.NativeChatClient, providerID string) engine.ChatCompleter {
	base := nativeCompleterAdapter{client: client, providerID: providerID}
	if streamer, ok := client.(toolgateway.NativeChatStreamClient); ok {
		return &nativeStreamingCompleterAdapter{nativeCompleterAdapter: base, streamer: streamer}
	}
	return &base
}

// engineSubjectFromContext 从会话上下文构建引擎诊断对象。
func engineSubjectFromContext(session *domain.Session, data *chatContextData) engine.DiagnosisSubject {
	subject := engine.DiagnosisSubject{}
	if session != nil && session.Context.AlertID != "" {
		subject.AlertID = session.Context.AlertID
	}
	if data != nil && data.Alert != nil {
		subject.AlertName = data.Alert.Name
		subject.ResourceType = data.Alert.ResourceType
		subject.ResourceName = data.Alert.ResourceName
		// 场景 Match 依赖指标口径标签（ces_namespace/metric_name）——
		// 缺标签时场景永远不得分，整个 v2 场景机制在生产空转。
		// 口径与 chat_tool_params/evidence_derive 的告警推导一致。
		subject.Labels = data.Alert.Labels
		subject.MetricCode = metricCodeFromAlert(data.Alert)
	}
	return subject
}

// metricCodeFromAlert 按告警标签/注解推导 namespace/metric 形式的指标码。
func metricCodeFromAlert(alert *AlertContext) string {
	namespace := strings.TrimSpace(alert.Labels["ces_namespace"])
	if namespace == "" {
		namespace = evidenceAnnotationString(alert.Annotations, "ces_namespace")
	}
	metric := strings.TrimSpace(alert.Labels["metric_name"])
	if metric == "" {
		metric = strings.TrimSpace(alert.Labels["ces_metric_name"])
	}
	if metric == "" {
		metric = evidenceAnnotationString(alert.Annotations, "ces_metric_name")
	}
	if metric == "" {
		metric = evidenceAnnotationString(alert.Annotations, "metric_name")
	}
	if namespace == "" || metric == "" {
		return ""
	}
	return namespace + "/" + metric
}
