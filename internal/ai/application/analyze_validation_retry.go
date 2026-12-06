package application

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/734965549/aiops/internal/ai/toolgateway"
	"github.com/734965549/aiops/pkg/logger"
)

const (
	chatValidationRetryPassed        = "passed"
	chatValidationRetryFailed        = "failed"
	chatValidationRetrySkippedBudget = "skipped_budget"
)

// retryAnalyzeValidation 对 analyze-alert 应用与 Chat 相同的引用校验重试策略：
// 首次模型输出引用非法时重试一次；通过则采用重试输出，否则采用服务端清洗后的首次输出。
func (s *AnalyzeService) retryAnalyzeValidation(ctx context.Context, providerID string, req toolgateway.ToolRequest, base, current *AnalyzeAlertResult, data *chatContextData) (*AnalyzeAlertResult, json.RawMessage, bool, string, map[string]any) {
	target := &ChatAnswer{Summary: current.Summary, Evidence: current.References, Recommendations: current.Recommendations}
	scrubbedTarget, validation := validateAnswerReferencesPreview(*target, data)
	if !validation.failed() {
		return current, nil, false, "", nil
	}
	payload := validationAuditPayload(validation)
	payload["initial_status"] = "failed"
	payload["strategy"] = "retry_once_then_redact"
	fallback := *current
	fallback.Summary = scrubbedTarget.Summary
	fallback.References = scrubbedTarget.Evidence
	fallback.Recommendations = scrubbedTarget.Recommendations
	outcome := chatValidationRetryFailed
	if s == nil || s.tools == nil {
		payload["retry_outcome"] = outcome
		return &fallback, nil, false, outcome, payload
	}
	retryReq := req
	retryReq.UserPrompt = buildChatValidationRetryPrompt(req.UserPrompt, validation, data)
	// 类型 b 使用 UserPrompt；类型 c 编排服务从 Payload 重建 Prompt。
	// 两处都携带同一份反馈，避免不同 provider 类型的重试语义分叉。
	retryPayload := make(map[string]any, len(req.Payload)+1)
	for key, value := range req.Payload {
		retryPayload[key] = value
	}
	retryPayload["validation_feedback"] = buildValidationFeedback(validation, data)
	retryReq.Payload = retryPayload
	resp, err := s.tools.Invoke(ctx, providerID, retryReq)
	if err != nil || resp == nil || !resp.Allowed || resp.Data == nil {
		if err != nil {
			logger.From(ctx).Warn("ai analyze validation retry failed", logger.Error(err))
		}
		payload["retry_outcome"] = outcome
		return &fallback, nil, true, outcome, payload
	}
	if degraded, _ := resp.Data["degraded"].(bool); degraded {
		payload["retry_outcome"] = outcome
		return &fallback, nil, true, outcome, payload
	}
	retryResult := *base
	retryResult.Recommendations = append([]string(nil), base.Recommendations...)
	retryResult.References = append([]string(nil), base.References...)
	mergeToolResponse(&retryResult, resp.Data)
	retryTarget := &ChatAnswer{Summary: retryResult.Summary, Evidence: retryResult.References, Recommendations: retryResult.Recommendations}
	_, retryValidation := validateAnswerReferencesPreview(*retryTarget, data)
	if retryValidation.failed() {
		logger.From(ctx).Warn("ai analyze validation retry still has invalid citations",
			logger.Int("unknown_ids", len(retryValidation.UnknownIDs)),
			logger.Int("failed_ids", len(retryValidation.FailedIDs)))
		payload["retry_outcome"] = outcome
		return &fallback, nil, true, outcome, payload
	}
	var raw json.RawMessage
	if encoded, marshalErr := json.Marshal(resp.Data); marshalErr == nil {
		raw = encoded
	}
	outcome = chatValidationRetryPassed
	payload["retry_outcome"] = outcome
	return &retryResult, raw, true, outcome, payload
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
