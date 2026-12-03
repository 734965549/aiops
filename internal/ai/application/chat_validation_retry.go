package application

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/734965549/aiops/pkg/logger"
)

const (
	chatValidationRetryPassed        = "passed"
	chatValidationRetryFailed        = "failed"
	chatValidationRetrySkippedBudget = "skipped_budget"
)

type chatValidationRetryResult struct {
	Answer    ChatAnswer
	RawOutput []byte
	Tokens    int
	Outcome   string
	Retried   bool
	// Validation 是首次校验失败摘要（计数、字段、证据 ID，无原文），供审计留存。
	Validation map[string]any
}

// answerWithValidationRetry 实现 design §5.4.9 的统一策略：
// 首次答案存在未知/失败证据引用时，用校验反馈强制模型重答一次；
// 重答通过则使用重答，否则回退到服务端清洗后的首次答案（降级路径）。
func (s *ChatService) answerWithValidationRetry(ctx context.Context, providerID, systemPrompt, prompt string, images []string, data *chatContextData, original ChatAnswer, originalRaw []byte, deadline time.Time, tokensUsed int) chatValidationRetryResult {
	out := s.answerWithValidationRetryCore(ctx, providerID, systemPrompt, prompt, images, data, original, originalRaw, deadline, tokensUsed)
	// 决策 4 措辞护栏作用于最终回答（无论是否经历引用重试），违规只追加不确定性说明并记审计。
	applyTrustWordingGuard(&out, data)
	return out
}

// applyTrustWordingGuard 对最终回答执行可信度措辞校验并合并审计计数。
func applyTrustWordingGuard(out *chatValidationRetryResult, data *chatContextData) {
	if out == nil {
		return
	}
	v := &answerValidation{}
	validateTrustWording(&out.Answer, data, v)
	if v.TrustWordingViolations == 0 {
		return
	}
	if out.Validation == nil {
		out.Validation = map[string]any{"initial_status": "passed", "strategy": "trust_wording_guard"}
	}
	out.Validation["trust_wording_violations"] = v.TrustWordingViolations
	out.Validation["trust_wording_names"] = v.TrustWordingNames
}

func (s *ChatService) answerWithValidationRetryCore(ctx context.Context, providerID, systemPrompt, prompt string, images []string, data *chatContextData, original ChatAnswer, originalRaw []byte, deadline time.Time, tokensUsed int) chatValidationRetryResult {
	scrubbed, validation := validateAnswerReferencesPreview(original, data)
	if !validation.failed() {
		return chatValidationRetryResult{Answer: original, RawOutput: originalRaw}
	}
	outcome := chatValidationRetryFailed
	validationPayload := validationAuditPayload(validation)
	validationPayload["initial_status"] = "failed"
	validationPayload["strategy"] = "retry_once_then_redact"
	fallback := chatValidationRetryResult{Answer: scrubbed, RawOutput: originalRaw, Outcome: outcome, Retried: true, Validation: validationPayload}
	if tokensUsed >= chatLoopTokenBudget || time.Until(deadline) <= 0 {
		fallback.Outcome = chatValidationRetrySkippedBudget
		fallback.Retried = false
		validationPayload["retry_outcome"] = chatValidationRetrySkippedBudget
		return fallback
	}
	retryPrompt := buildChatValidationRetryPrompt(prompt, validation, data)
	remaining := time.Until(deadline)
	callCtx, cancel := context.WithTimeout(ctx, remaining)
	result, err := s.completeModel(callCtx, providerID, systemPrompt, retryPrompt, images)
	cancel()
	if err != nil {
		validationPayload["retry_outcome"] = chatValidationRetryFailed
		logger.From(ctx).Warn("ai chat validation retry failed",
			logger.String("provider_id", providerID), logger.Error(err))
		return fallback
	}
	if result == nil {
		validationPayload["retry_outcome"] = chatValidationRetryFailed
		return fallback
	}
	fallback.Tokens = result.Tokens
	if result.Partial {
		validationPayload["retry_outcome"] = chatValidationRetryFailed
		return fallback
	}
	retryAnswer, parseErr := parseChatAnswer(result.Content)
	if parseErr != nil {
		validationPayload["retry_outcome"] = chatValidationRetryFailed
		logger.From(ctx).Warn("ai chat validation retry output invalid",
			logger.String("provider_id", providerID), logger.Error(parseErr))
		return fallback
	}
	_, retryValidation := validateAnswerReferencesPreview(retryAnswer, data)
	if retryValidation.failed() {
		validationPayload["retry_outcome"] = chatValidationRetryFailed
		logger.From(ctx).Warn("ai chat validation retry still has invalid citations",
			logger.String("provider_id", providerID),
			logger.Int("unknown_ids", len(retryValidation.UnknownIDs)),
			logger.Int("failed_ids", len(retryValidation.FailedIDs)))
		return fallback
	}
	validationPayload["retry_outcome"] = chatValidationRetryPassed
	return chatValidationRetryResult{
		Answer: retryAnswer, RawOutput: []byte(extractJSONObject(result.Content)),
		Tokens: result.Tokens, Outcome: chatValidationRetryPassed, Retried: true, Validation: validationPayload,
	}
}

// buildValidationFeedback 组装可安全送入模型的结构化校验反馈。
// 只含证据 ID 和重答指令，不包含上一版回答原文。
func buildValidationFeedback(validation *answerValidation, data *chatContextData) map[string]any {
	supported, _ := runEvidenceClassify(data)
	validIDs := make([]string, 0, len(supported))
	for id := range supported {
		validIDs = append(validIDs, id)
	}
	sort.Strings(validIDs)
	return map[string]any{
		"instruction":          "上一版回答包含不属于本次运行、状态非 ok 或 pointer 不存在的证据引用。必须重新输出完整最终 answer JSON，不得输出 tool_requests；只能引用 valid_evidence_ids 中的证据和真实存在的 pointer，无法确认时省略证据引用并在 uncertainties 说明。",
		"unknown_evidence_ids": validation.UnknownIDs,
		"failed_evidence_ids":  validation.FailedIDs,
		"valid_evidence_ids":   validIDs,
		"invalid_pointers":     validation.InvalidPointers,
	}
}

// buildChatValidationRetryPrompt 把校验失败原因以结构化反馈追加到同一输入。
// 只包含证据 ID 与计数，不回放模型原文，避免把潜在敏感回答再次写入 Prompt。
func buildChatValidationRetryPrompt(basePrompt string, validation *answerValidation, data *chatContextData) string {
	feedback := buildValidationFeedback(validation, data)
	var body map[string]any
	if err := json.Unmarshal([]byte(basePrompt), &body); err == nil && body != nil {
		body["validation_feedback"] = feedback
		if raw, err := json.Marshal(body); err == nil {
			return string(raw)
		}
	}
	encoded, _ := json.Marshal(feedback)
	return strings.TrimSpace(basePrompt) + "\n\nvalidation_feedback=" + string(encoded)
}
