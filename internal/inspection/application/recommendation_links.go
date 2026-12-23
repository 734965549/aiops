package application

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/734965549/aiops/internal/inspection/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// 建议落地闭环：关联处置预案/知识文档 + 采纳或转执行后的效果验证回写。
// 关联字段为业务 ID（不存自增 ID）；校验经装配层适配的只读端口完成，
// 巡检上下文不反向 import runbook/knowledge 实现。

const (
	recommendationLinkMaxRunes   = 64
	recommendationEffectMaxRunes = 1000
)

// UpdateRecommendationLinksInput 更新建议关联信息；nil 表示保留原值，空串表示清空。
type UpdateRecommendationLinksInput struct {
	RunbookTemplateID   *string
	KnowledgeDocumentID *string
}

// SubmitRecommendationEffectInput 记录建议落地后的效果验证。
type SubmitRecommendationEffectInput struct {
	Status string
	Note   string
}

// SetReferenceValidator 注入关联对象存在性校验端口；nil 时仅允许清空关联。
func (s *RecommendationService) SetReferenceValidator(port RecommendationReferencePort) {
	if s != nil {
		s.references = port
	}
}

// SetKnowledgeEffectFeedback 注入知识文档有效性回写端口（best-effort）。
func (s *RecommendationService) SetKnowledgeEffectFeedback(port KnowledgeEffectFeedbackPort) {
	if s != nil {
		s.knowledgeFeedback = port
	}
}

func (s *RecommendationService) UpdateLinks(
	ctx context.Context,
	actor Actor,
	recommendationID string,
	in UpdateRecommendationLinksInput,
) (*domain.Recommendation, error) {
	if s == nil || s.recs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "recommendation service is not enabled")
	}
	rec, err := s.recs.GetByID(ctx, recommendationID)
	if err != nil {
		return nil, mapInspectionDomainErr(err)
	}
	runbookID := rec.RunbookTemplateID
	if in.RunbookTemplateID != nil {
		runbookID = strings.TrimSpace(*in.RunbookTemplateID)
	}
	docID := rec.KnowledgeDocumentID
	if in.KnowledgeDocumentID != nil {
		docID = strings.TrimSpace(*in.KnowledgeDocumentID)
	}
	if utf8.RuneCountInString(runbookID) > recommendationLinkMaxRunes ||
		utf8.RuneCountInString(docID) > recommendationLinkMaxRunes {
		return nil, apperr.New(apperr.CodeInvalidArgument, "recommendation link id is too long")
	}
	if err := s.validateRecommendationLinks(ctx, runbookID, docID); err != nil {
		return nil, err
	}
	rec.RunbookTemplateID = runbookID
	rec.KnowledgeDocumentID = docID
	if err := s.recs.Update(ctx, rec); err != nil {
		return nil, mapInspectionDomainErr(err)
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "inspection_recommendation", ResourceID: rec.RecommendationID,
		Action: AuditRecLinkUpdate, UserID: actor.UserID,
		Payload: map[string]any{
			"finding_id": rec.FindingID, "runbook_template_id": runbookID,
			"knowledge_document_id": docID,
		},
	})
	return rec, nil
}

func (s *RecommendationService) validateRecommendationLinks(ctx context.Context, runbookID, docID string) error {
	if runbookID == "" && docID == "" {
		return nil
	}
	if s.references == nil {
		return apperr.New(apperr.CodeFailedPrecondition, "recommendation reference validator is not configured")
	}
	if runbookID != "" {
		ok, err := s.references.RunbookTemplateExists(ctx, runbookID)
		if err != nil {
			return apperr.Wrap(err, apperr.CodeInternal, "validate runbook template failed")
		}
		if !ok {
			return apperr.Newf(apperr.CodeInvalidArgument, "runbook template %q not found", runbookID)
		}
	}
	if docID != "" {
		ok, err := s.references.KnowledgeDocumentExists(ctx, docID)
		if err != nil {
			return apperr.Wrap(err, apperr.CodeInternal, "validate knowledge document failed")
		}
		if !ok {
			return apperr.Newf(apperr.CodeInvalidArgument, "knowledge document %q not found", docID)
		}
	}
	return nil
}

// SubmitEffect 记录效果验证（effective/ineffective/inconclusive）。
// 仅 accepted / execution_created 可回写；dismissed 与 open 返回 412。
// 关联知识文档存在时，有效/无效结论 best-effort 回写文档有效性计数。
func (s *RecommendationService) SubmitEffect(
	ctx context.Context,
	actor Actor,
	recommendationID string,
	in SubmitRecommendationEffectInput,
) (*domain.Recommendation, error) {
	if s == nil || s.recs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "recommendation service is not enabled")
	}
	rec, err := s.recs.GetByID(ctx, recommendationID)
	if err != nil {
		return nil, mapInspectionDomainErr(err)
	}
	status := domain.RecommendationEffectStatus(strings.ToLower(strings.TrimSpace(in.Status)))
	if !status.IsValid() {
		return nil, apperr.New(apperr.CodeInvalidArgument, "effect status must be effective, ineffective or inconclusive")
	}
	if rec.Status != domain.RecommendationAccepted && rec.Status != domain.RecommendationExecutionCreated {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "only accepted or execution_created recommendations can record effect")
	}
	note := strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(note) > recommendationEffectMaxRunes {
		return nil, apperr.New(apperr.CodeInvalidArgument, "effect note is too long")
	}
	now := time.Now().UTC()
	rec.Effect = domain.RecommendationEffect{
		Status: status, Note: note, VerifiedBy: strings.TrimSpace(actor.UserID), VerifiedAt: &now,
	}
	if err := s.recs.Update(ctx, rec); err != nil {
		return nil, mapInspectionDomainErr(err)
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "inspection_recommendation", ResourceID: rec.RecommendationID,
		Action: AuditRecEffect, UserID: actor.UserID,
		Payload: map[string]any{
			"finding_id": rec.FindingID, "effect_status": string(status),
			"knowledge_document_id": rec.KnowledgeDocumentID,
		},
	})
	if rec.KnowledgeDocumentID != "" && s.knowledgeFeedback != nil && status != domain.RecommendationEffectInconclusive {
		useful := status == domain.RecommendationEffectEffective
		if err := s.knowledgeFeedback.RecordKnowledgeEffectFeedback(ctx, actor, rec.KnowledgeDocumentID, useful); err != nil {
			logger.From(ctx).Warn("recommendation effect feedback to knowledge document failed",
				logger.String("knowledge_document_id", rec.KnowledgeDocumentID), logger.Error(err))
		}
	}
	return rec, nil
}
