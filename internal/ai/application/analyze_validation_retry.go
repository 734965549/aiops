package application

import (
	"context"
	"encoding/json"

	"github.com/734965549/aiops/internal/ai/toolgateway"
	"github.com/734965549/aiops/pkg/logger"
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
