package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/toolgateway"
	"github.com/734965549/aiops/pkg/logger"
)

// 新引擎生成路径（adr 决策 7 灰度迁移）：外层编排（会话/幂等/采集/收尾/审计）
// 与旧引擎完全一致，仅替换生成内核——意图路由 + 原生工具循环 + 自由文本回答。
// 不支持的能力（图片输入、provider 无原生协议）回退旧循环，保证灰度期行为连续。

// useEngineV2 判定本轮是否走新引擎：开关开启、无图片、provider 支持原生协议。
func (s *ChatService) useEngineV2(providerID string, images []string) bool {
	if !s.engineV2Enabled || len(images) > 0 {
		return false
	}
	native, ok := s.chat.(toolgateway.NativeChatClient)
	return ok && native.SupportsNativeTools(providerID)
}

// generateWithEngineV2 是与 generateWithLoop 平行的生成内核。
// 共享同一 chatContextData：预取证据已在其中，桥接执行器继续向其追加观测，
// 收尾阶段的信封校验/审计/关联链路与旧引擎完全一致（决策 2 单一证据账本）。
func (s *ChatService) generateWithEngineV2(ctx context.Context, providerID, userID, question string, session *domain.Session, history []ChatHistoryMessage, data *chatContextData) chatGeneration {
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
	// 场景提示词附加段：引擎按场景包注入（决策 1：领域规则进场景包）。
	subject := engineSubjectFromContext(session, data)
	if scenario := engine.SelectScenario(subject); scenario != nil {
		if appendix := strings.TrimSpace(scenario.PromptAppendix()); appendix != "" {
			systemPrompt += "\n\n" + appendix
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
	prompt, _, _ := buildChatUserPromptWithBudget(ChatPromptInput{
		Question: question, Context: session.Context, TimeRange: session.Context.TimeRange,
		Now:   s.now().Unix(),
		Alert: alertSnapshot(data.Alert), Observations: data.Observations,
		Mode: data.ConversationMode,
	}, 0, 0)
	// 证据复用视图：会话内已有信封（含本轮预取）参与 reuse 计数与新鲜度判定。
	// payload 原样透传：信封是权威载体（决策 2），场景按类型断言消费。
	prior := make([]engine.Evidence, 0, len(data.EvidenceItems))
	for _, env := range data.EvidenceItems {
		prior = append(prior, engine.Evidence{
			EvidenceID: env.EvidenceID, Type: env.Type, Subject: env.Subject, Status: env.Status,
			Payload: env.Payload,
		})
	}
	intent := engine.RouteIntent(engine.RouteInput{
		FirstTurn: len(history) == 0, Question: question, HasEvidence: len(prior) > 0,
	})
	// 回合预算与旧引擎同口径：context 截断即循环终止。
	budget := s.turnBudget
	if budget <= 0 {
		budget = chatDefaultTurnBudget
	}
	inputBudget, _ := s.promptBudgetFor(providerID)
	runCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	executor := &engineToolExecutor{svc: s, userID: userID, session: session, data: data}
	out, err := engine.Run(runCtx, &nativeCompleterAdapter{client: native, providerID: providerID},
		executor, engineEvidenceSink{}, nativeToolSpecsFromRegistry(), engine.LoopInput{
			ProviderID: providerID, SystemPrompt: systemPrompt, Question: prompt,
			History: nativeHistory, Subject: subject, Intent: intent, PriorEvidence: prior,
			// 3.7c：逐轮裁剪预算与文本协议同源——provider 窗口感知。
			MaxPromptTokens: inputBudget,
		})
	if err != nil {
		logger.From(ctx).Warn("ai engine v2 run failed",
			logger.String("provider_id", providerID), logger.Error(err))
		return chatGeneration{
			Answer: degradedChatAnswer(chatDegradedModelUnavailable, evidence),
			Status: chatStatusDegraded, ProviderID: providerID,
			Validation: map[string]any{
				"engine": "v2", "tool_protocol": "native", "intent": string(intent),
			},
		}
	}
	data.LoopRounds = out.ToolRounds
	// 时序修正：循环内工具补采的证据在桥接共享上下文中后到达，
	// 不参与 loop 内部基于输入快照的推导——此处按最新信封集重推导，
	// 保证平台事实覆盖本轮全部已落证据（决策 4）。
	if scenario := engine.SelectScenario(subject); scenario != nil {
		latest := make([]engine.Evidence, 0, len(data.EvidenceItems))
		for _, env := range data.EvidenceItems {
			latest = append(latest, engine.Evidence{
				EvidenceID: env.EvidenceID, Type: env.Type, Subject: env.Subject, Status: env.Status,
				Payload: env.Payload,
			})
		}
		out.Facts = scenario.DeriveFacts(latest)
		out.RootCause = scenario.Classify(out.Facts, latest)
	}
	answer := ChatAnswer{Summary: out.FinalText}
	if strings.TrimSpace(out.FinalText) == "" {
		// 预算耗尽或模型未产出最终文本：按不完整回答语义处理，保留已获证据。
		answer = degradedChatAnswer(chatDegradedTurnBudgetExceeded, evidence)
		answer.DegradedReason = chatDegradedTurnBudgetExceeded
		validation := map[string]any{
			"engine": "v2", "tool_protocol": "native", "intent": string(intent),
			"scenario": out.ScenarioCode,
		}
		if out.PromptTrimExhausted {
			// 3.7c：裁到最小仍超输入预算与模型未产出文本是可区分的审计事实。
			validation["prompt_trim_exhausted"] = true
		}
		return chatGeneration{
			Answer: answer, Status: chatStatusDegraded, ProviderID: providerID,
			Validation: validation,
		}
	}
	gen := chatGeneration{
		Answer: answer, Status: chatStatusOK, ProviderID: providerID,
		EngineFacts: out.Facts, EngineRootCause: out.RootCause,
		Validation: map[string]any{
			"tool_protocol":   out.Protocol,
			"evidence_reused": out.EvidenceReused,
			"engine":          "v2",
			"intent":          string(intent),
			"scenario":        out.ScenarioCode,
		},
	}
	if out.PromptTrimDroppedHistory > 0 {
		gen.Validation["prompt_trim_dropped_history"] = out.PromptTrimDroppedHistory
	}
	if out.PromptTrimTruncatedTools > 0 {
		gen.Validation["prompt_trim_truncated_tools"] = out.PromptTrimTruncatedTools
	}
	return gen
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
		metric = evidenceAnnotationString(alert.Annotations, "metric_name")
	}
	if namespace == "" || metric == "" {
		return ""
	}
	return namespace + "/" + metric
}
