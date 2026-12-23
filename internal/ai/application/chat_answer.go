package application

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

// chatGeneration 是一次回答生成结果。
type chatGeneration struct {
	Answer     ChatAnswer
	Status     string
	ProviderID string
	Tokens     int
	// Aborted 表示流式回调失败（通常是客户端断开），调用方不得落 assistant 消息。
	Aborted bool
	// FallbackNote 非空表示所选模型不可用、已回退默认模型；最终写入 answer.uncertainties。
	FallbackNote string
	// RawOutput 是模型最终结构化 answer JSON 原始对象；降级/非法输出为空。
	RawOutput []byte
	// Validation 是服务端引用校验摘要（计数、字段、证据 ID，无原文）。
	Validation map[string]any
	// EngineFacts/EngineRootCause 是新引擎场景推导结果（adr 决策 4）；
	// 非空时收尾以场景事实装配诊断附件，替代旧引擎 buildDiagnosis 推导。
	EngineFacts     []engine.Fact
	EngineRootCause *engine.RootCause
	EngineScenario  string
}

// generateAnswer 解析本次使用的模型并调用受限 Agent Loop。
// 所选模型不可用/禁用时回退默认模型，并在回答不确定性中说明，不直接让请求失败。
func (s *ChatService) generateAnswer(ctx context.Context, userID, question string, session *domain.Session, history []ChatHistoryMessage, data *chatContextData, requestedProviderID string, images []string) chatGeneration {
	providerID, fallbackNote, ok := s.resolveChatProvider(requestedProviderID)
	if !ok {
		var evidence []string
		if data != nil {
			evidence = observationEvidenceLines(*data)
		}
		return chatGeneration{
			Answer: degradedChatAnswer(chatDegradedModelUnavailable, evidence),
			Status: chatStatusDegraded, FallbackNote: fallbackNote,
		}
	}
	// 批次 4.2 起 v2 是唯一生成内核：意图路由 + 原生工具循环 + 自由文本回答。
	// 不支持原生协议的 provider 在消息入口已被显式拒绝；此处再兜底——
	// provider 运行期被热改/摘除的竞态按模型不可用如实降级（防御纵深）。
	var generation chatGeneration
	if !s.chatNativeSupported(providerID) {
		var evidence []string
		if data != nil {
			evidence = observationEvidenceLines(*data)
		}
		return chatGeneration{
			Answer: degradedChatAnswer(chatDegradedModelUnavailable, evidence),
			Status: chatStatusDegraded, FallbackNote: fallbackNote,
		}
	}
	generation = s.generateWithEngineV2(ctx, providerID, userID, question, session, history, data, images)
	generation.FallbackNote = fallbackNote
	return generation
}

// finalizeAnswer 由服务端补齐动作、证据与确认语义（模型输出的 actions 一律忽略）。
func (s *ChatService) finalizeAnswer(ctx context.Context, userID string, session *domain.Session, userMessageID string, data *chatContextData, gen *chatGeneration) {
	answer := &gen.Answer
	if data.ConversationMode == chatConversationModeFollowup && !answer.Degraded && !answer.Incomplete {
		// 追问模式是服务端强约束的表达层切换：保留模型自然语言正文与按需数组，
		// 但风险/确认语义收窄——纯答疑默认 info；只有模型显式升级风险时才保留。
		answer.ConversationMode = chatConversationModeFollowup
		if answer.RiskLevel == "" {
			answer.RiskLevel = "info"
		}
	} else if data.ConversationMode == chatConversationModeCasual && !answer.Degraded && !answer.Incomplete {
		answer.ConversationMode = chatConversationModeCasual
		// 普通对话是服务端强约束，不信任模型是否严格遵守 Prompt：
		// 成功闲聊永远不带诊断数组、风险语义、确认动作或上下文不足横条。
		answer.Evidence = []string{}
		answer.Impact = []string{}
		answer.Recommendations = []string{}
		answer.RecommendationItems = nil
		answer.RiskLevel = "info"
		answer.RequireConfirm = false
		answer.Rollback = "无变更动作"
		answer.Uncertainties = []string{}
		answer.Inferences = nil
		answer.InsufficientContext = false
	} else {
		answer.ConversationMode = ""
	}
	promptVersion := chatPromptVersion
	switch answer.ConversationMode {
	case chatConversationModeCasual:
		promptVersion = chatCasualPromptVersion
	case chatConversationModeFollowup:
		promptVersion = chatFollowupPromptVersion
	}
	if strings.TrimSpace(answer.RiskLevel) == "" {
		// v4 自由文本回答不再携带风险分级字段；保持 info 语义避免前端空标签。
		answer.RiskLevel = "info"
	}
	answer.Analysis = s.chatAnalysisMeta(ctx, gen.ProviderID, s.now(), promptVersion)
	if answer.Evidence == nil {
		answer.Evidence = []string{}
	}
	if len(answer.Evidence) == 0 {
		answer.Evidence = observationEvidenceLines(*data)
	}
	answer.Evidence = filterAnswerEvidence(answer.Evidence, *data)
	if len(answer.Evidence) == 0 {
		answer.Evidence = observationEvidenceLines(*data)
	}
	if len(answer.Evidence) == 0 {
		answer.Evidence = []string{}
	}
	if answer.Impact == nil {
		answer.Impact = []string{}
	}
	if answer.Recommendations == nil {
		answer.Recommendations = []string{}
	}
	if answer.Uncertainties == nil {
		answer.Uncertainties = []string{}
	}
	answer.Diagnosis = nil
	if len(gen.EngineFacts) > 0 || gen.EngineRootCause != nil {
		// 新引擎路径：诊断附件由场景推导事实与分类装配（决策 4 权威载体），
		// 不再走旧引擎的场景分支推导。
		answer.Diagnosis = diagnosisFromEngineOutput(gen.EngineFacts, gen.EngineRootCause, gen.EngineScenario)
		// 顺序保真：平台推断先于模型推断（与旧引擎装配一致），
		// 故整形状态填充先于模型推断追加。
		fillPostgresShapingState(answer.Diagnosis, data)
		fillHostsatShapingState(answer.Diagnosis, data)
		fillRDSConnShapingState(answer.Diagnosis, data)
		fillELBShapingState(answer.Diagnosis, data)
		fillEVSShapingState(answer.Diagnosis, data)
		fillDMSShapingState(answer.Diagnosis, data)
		fillDCSShapingState(answer.Diagnosis, data)
		fillRDSInstShapingState(answer.Diagnosis, data)
		fillECSProcShapingState(answer.Diagnosis, data)
		fillOBSShapingState(answer.Diagnosis, data)
		if genericFacts := buildGenericResourceHealthFacts(data); len(genericFacts) > 0 {
			existing := map[string]bool{}
			for _, fact := range answer.Diagnosis.Facts {
				existing[fact.EvidenceID+"|"+fact.Statement] = true
			}
			prepend := make([]ChatDiagnosisFact, 0, len(genericFacts))
			for _, fact := range genericFacts {
				if !existing[fact.EvidenceID+"|"+fact.Statement] {
					prepend = append(prepend, fact)
				}
			}
			answer.Diagnosis.Facts = append(prepend, answer.Diagnosis.Facts...)
		}
		answer.Diagnosis.Inferences = append(answer.Diagnosis.Inferences, answer.Inferences...)
	} else if diagnosis := buildDiagnosis(data); diagnosis != nil {
		diagnosis.Inferences = append(diagnosis.Inferences, answer.Inferences...)
		answer.Diagnosis = diagnosis
	}
	answer.Inferences = nil
	// postgres 长事务场景保留确定性根因分类与平台事实注入，但不再覆盖模型生成的
	// summary / recommendations。平台模板只在模型失败、字段缺失或文本无事实锚点时兜底，
	// 避免把可定位的会话事实替换为固定套话。
	if diagnosis := answer.Diagnosis; diagnosis != nil && diagnosis.scenario == DiagnosisScenarioPostgresLongTransaction {
		for _, line := range postgresDiagnosisEvidenceLines(diagnosis) {
			answer.Evidence = appendUniqueString(answer.Evidence, line)
		}
		followup := answer.ConversationMode == chatConversationModeFollowup
		// 降级回答保留真实失败原因，不得用诊断模板冒充回答（v4.1 修复）；
		// 模板只在非降级的空正文/无事实锚点正文上兜底。
		if !answer.Degraded && (strings.TrimSpace(answer.Summary) == "" || (!followup && !postgresTextHasConcreteFacts(answer.Summary, diagnosis))) {
			answer.Summary = postgresDiagnosisSummary(diagnosis)
		}
		if !followup && (len(answer.Recommendations) == 0 || !postgresTextHasConcreteFacts(strings.Join(answer.Recommendations, " "), diagnosis)) {
			answer.Recommendations = postgresDiagnosisRecommendations(diagnosis)
			answer.RecommendationItems = postgresRecommendationItems(answer.Recommendations)
		}
		answer.Uncertainties = appendUniqueString(answer.Uncertainties, diagnosis.RootCause.Statement)
		if len(answer.Impact) == 0 {
			if diagnosis.RootCause.Code == "lock_wait" {
				answer.Impact = []string{"锁等待可能阻塞相关事务；实际业务影响需结合阻塞链和应用日志确认。"}
			} else {
				answer.Impact = []string{"长事务可能影响 WAL 清理、vacuum 和锁获取；实际业务影响需结合会话与应用日志确认。"}
			}
		}
		if strings.TrimSpace(answer.Rollback) == "" {
			answer.Rollback = "无变更动作"
		}
		if diagnosis.RootCause.Status == "undetermined" {
			answer.InsufficientContext = true
			if gen.Status == chatStatusOK {
				gen.Status = chatStatusInsufficientContext
			}
		}
	}

	// 缺失证据渲染场景通用（3.7a 统一硬化）：任何场景填充 MissingEvidence
	// 即进 uncertainties——此前只在 PG 专属块内渲染，hostsat 链路空转。
	if diagnosis := answer.Diagnosis; diagnosis != nil && len(diagnosis.MissingEvidence) > 0 {
		answer.Uncertainties = appendUniqueString(answer.Uncertainties, "缺失证据："+strings.Join(diagnosis.MissingEvidence, "、"))
	}

	// 服务端回答校验（design §5.4）：模型文本中的证据引用必须属于本次
	// 运行且 status=ok；违规引用降级移除并写审计，原样展示即违规。
	validation := validateAnswerReferences(answer, data)
	// 决策 4 措辞护栏（批次 4.2 重接线）：原仅挂在 legacy 校验重试链上，
	// v2 回答从未覆盖——接入双引擎共享收尾，违规追加不确定性说明，
	// 计数随 validation 元数据持久化（ai_analysis_output.validation 审计通道）。
	validateTrustWording(answer, data, validation)
	validationPayload := validationAuditPayload(validation)
	if validation.TrustWordingViolations > 0 {
		validationPayload["trust_wording_violations"] = validation.TrustWordingViolations
		validationPayload["trust_wording_names"] = validation.TrustWordingNames
	}
	validationPayload["status"] = "passed"
	answer.RecommendationItems = annotateRecommendationItems(answer.Recommendations, answer.RecommendationItems, data)
	if validation.failed() {
		validationPayload["status"] = "failed"
		payload := validationAuditPayload(validation)
		payload["session_id"] = session.SessionID
		payload["message_id"] = userMessageID
		s.recordAudit(ctx, userID, "ai", session.SessionID, AuditAnswerValidation, payload)
	}
	// 引擎元数据合并而非覆盖（adr 决策 7/契约附录 C）：生成内核写入的
	// engine/intent/scenario/tool_protocol/evidence_reused 必须随校验元数据持久化。
	// 校验计算键（status/违规明细）与引擎键命名不相交；冲突时以校验计算为准。
	// 批次 4.2 起 v2 是唯一内核，legacy 补标通道已退役。
	if gen.Validation != nil {
		for key, value := range gen.Validation {
			if _, exists := validationPayload[key]; !exists {
				validationPayload[key] = value
			}
		}
	}
	gen.Validation = validationPayload

	// 模型回退说明放在最前，确保用户/审计能看到“所选模型不可用”的事实。
	if note := strings.TrimSpace(gen.FallbackNote); note != "" && answer.ConversationMode != chatConversationModeCasual {
		answer.Uncertainties = append([]string{note}, answer.Uncertainties...)
	}

	actions := make([]ChatAction, 0, 3)
	if data.ConversationMode != chatConversationModeCasual && s.tools != nil {
		proposeObs := s.checkTool(ctx, userID, chatToolExecutionPropose)
		// 记录提议动作的权限校验，便于审计追溯；不进入本轮模型观测。
		data.ToolCalls = append(data.ToolCalls, domain.ToolCall{
			ToolCode: proposeObs.ToolCode, Allowed: proposeObs.Allowed, Mode: proposeObs.Mode,
			Reason: proposeObs.Reason, Status: proposeObs.Status,
			Summary: "生成执行计划的权限校验（真实执行仍须人工确认）",
		})
		s.recordAudit(ctx, userID, "ai", session.SessionID, AuditToolInvoke, map[string]any{
			"session_id": session.SessionID, "message_id": userMessageID,
			"tool_code": proposeObs.ToolCode, "allowed": proposeObs.Allowed,
			"mode": proposeObs.Mode, "status": proposeObs.Status, "reason": proposeObs.Reason,
			"result": toolAuditResult(proposeObs),
		})
		action := ChatAction{
			Code: "execution.propose", Label: "生成执行计划",
			Allowed: proposeObs.Allowed, Target: "/executions",
		}
		if !proposeObs.Allowed {
			action.Reason = proposeObs.Reason
		}
		actions = append(actions, action)
	}
	// 告警上下文被数据范围拒绝时不给跳转入口，避免把用户引到无权查看的详情页。
	if alertID := strings.TrimSpace(session.Context.AlertID); alertID != "" && !data.AlertDenied {
		actions = append(actions, ChatAction{
			Code: "view.alert", Label: "查看告警详情", Allowed: true,
			Target: "/alerts?alert_id=" + url.QueryEscape(alertID),
		})
	}
	if am := alertMetricEvidence(data); am != nil && len(am.Metrics) > 0 {
		actions = append(actions, ChatAction{
			Code: "view.metrics", Label: "查看指标", Allowed: true, Target: "/observability",
		})
	}
	// 批次 L5h：本回合模型经 execution.tasks.propose 创建的待确认任务给出直达入口。
	proposals := proposalActions(data)
	actions = append(actions, proposals...)
	answer.Actions = actions
	// 中高风险回答或模型显式要求时提示人工确认；任何真实执行都还要走 Execution 状态机。
	// 本回合存在模型提议的待确认任务时一律提示人工确认（无论回答风险等级）。
	if chatRiskRank(answer.RiskLevel) >= 2 || len(proposals) > 0 {
		answer.RequireConfirm = true
	}
}

func filterAnswerEvidence(lines []string, data chatContextData) []string {
	// adr 决策 2：与 runEvidenceClassify 同口径，只认证据信封。
	supported, failed := runEvidenceClassify(&data)
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		blocked := false
		for id := range failed {
			if strings.Contains(line, id) {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}
		if strings.HasPrefix(line, "observability evidence ") {
			id := strings.TrimSpace(strings.TrimPrefix(line, "observability evidence "))
			if _, ok := supported[id]; !ok {
				continue
			}
		}
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func observationEvidenceLines(data chatContextData) []string {
	out := make([]string, 0, 4)
	if data.Alert != nil {
		out = append(out, fmt.Sprintf(
			"告警 %s（级别 %s，状态 %s，应用 %s，资源 %s）",
			data.Alert.Name, data.Alert.Severity, data.Alert.Status,
			data.Alert.ApplicationName, data.Alert.ResourceName,
		))
	}
	// 分组辅助访问保持输出行顺序与迁移前一致：主指标 -> 伴随饱和度 -> PG 锚点。
	if am := alertMetricEvidence(&data); am != nil && am.Status == EvidenceStatusOK {
		for _, id := range evidenceIDs(am) {
			out = append(out, "observability evidence "+id)
		}
	}
	if rs := resourceSaturationEvidence(&data); rs != nil && rs.Status == EvidenceStatusOK {
		for _, id := range evidenceIDs(rs) {
			out = append(out, "observability evidence "+id)
		}
	}
	if pg := postgresEvidencePayload(&data); pg != nil {
		for _, anchor := range postgresEvidenceAnchors(pg) {
			if anchor.Status == EvidenceStatusOK {
				out = append(out, "observability evidence "+anchor.ID)
			}
		}
	}
	return out
}

// rateLimitedChatAnswer 把 provider 限流转换为带预计恢复时间的保守回答。
func rateLimitedChatAnswer(rateErr *toolgateway.RateLimitError, evidence []string) ChatAnswer {
	answer := degradedChatAnswer(chatDegradedRateLimited, evidence)
	reset := time.Duration(0)
	if rateErr != nil {
		reset = rateErr.ResetAfter
		if reset <= 0 {
			reset = rateErr.RetryAfter
		}
	}
	hint := "模型服务当前限流，请稍后重试。"
	if reset > 0 {
		hint = "模型服务当前限流，预计" + humanizeRetryAfter(reset) + "恢复，请稍后再试。"
	}
	answer.Uncertainties = append([]string{hint}, answer.Uncertainties...)
	return answer
}

// humanizeRetryAfter 把等待时长转为用户可读文本（向上取整到秒/分钟/小时）。
func humanizeRetryAfter(delay time.Duration) string {
	if delay <= 0 {
		return ""
	}
	if delay >= time.Hour {
		return fmt.Sprintf("约 %d 小时后", int((delay+time.Hour-1)/time.Hour))
	}
	if delay >= time.Minute {
		return fmt.Sprintf("约 %d 分钟后", int((delay+time.Minute-1)/time.Minute))
	}
	return fmt.Sprintf("约 %d 秒后", int((delay+time.Second-1)/time.Second))
}
