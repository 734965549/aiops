package application

import (
	"context"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/logger"
	httpx "github.com/734965549/aiops/pkg/transport/http"
)

// recordChatAnalysisOutput 在 assistant 消息落库后按 best-effort 留存本轮回答。
// 失败只记日志：输出留存不阻断已经完成的对话主链路。
func (s *ChatService) recordChatAnalysisOutput(ctx context.Context, userID string, session *domain.Session, assistantID string, data *chatContextData, generation *chatGeneration) {
	if s == nil || s.analysisOutputs == nil || session == nil || generation == nil {
		return
	}
	var coverage any
	if generation.Answer.Diagnosis != nil && generation.Answer.Diagnosis.Coverage != nil {
		coverage = generation.Answer.Diagnosis.Coverage
	}
	windowStart, windowEnd := int64(0), int64(0)
	if data != nil && alertMetricEvidence(data) != nil {
		windowStart, windowEnd = alertMetricEvidence(data).WindowStart, alertMetricEvidence(data).WindowEnd
	}
	if windowStart == 0 && data != nil && resourceSaturationEvidence(data) != nil {
		windowStart, windowEnd = resourceSaturationEvidence(data).WindowStart, resourceSaturationEvidence(data).WindowEnd
	}
	if windowStart == 0 && data != nil && postgresEvidencePayload(data) != nil {
		windowStart, windowEnd = postgresEvidencePayload(data).WindowStart, postgresEvidencePayload(data).WindowEnd
	}
	providerName, model, promptVersion := "", "", chatPromptVersion
	if generation.Answer.Analysis != nil {
		providerName = generation.Answer.Analysis.ProviderName
		model = generation.Answer.Analysis.Model
		if generation.Answer.Analysis.PromptVersion != "" {
			promptVersion = generation.Answer.Analysis.PromptVersion
		}
	}
	input := AnalysisOutputInput{
		RunType: domain.AnalysisOutputRunChatMessage, RunID: assistantID,
		UserID: userID, AlertID: session.Context.AlertID, SessionID: session.SessionID, MessageID: assistantID,
		TraceID: httpx.TraceIDFromCtx(ctx), ProviderID: generation.ProviderID,
		ProviderName: providerName, Model: model, PromptVersion: promptVersion,
		Status: generation.Status, WindowStart: windowStart, WindowEnd: windowEnd,
		RawOutput: generation.RawOutput, FinalAnswer: generation.Answer,
		Validation: generation.Validation, EvidenceRefs: evidenceAuditEntries(data), Coverage: coverage,
	}
	if err := s.analysisOutputs.Record(ctx, input); err != nil {
		logger.From(ctx).Warn("ai chat analysis output persist failed",
			logger.String("session_id", session.SessionID), logger.String("message_id", assistantID), logger.Error(err))
	}
}
