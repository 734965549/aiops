package http

import (
	inspectionapp "github.com/734965549/aiops/internal/inspection/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
)

type recommendationLinksRequest struct {
	RunbookTemplateID   *string `json:"runbook_template_id"`
	KnowledgeDocumentID *string `json:"knowledge_document_id"`
}

// UpdateRecommendationLinks PUT /api/inspections/recommendations/:recommendation_id/links
// 关联/解除 Runbook 预案模板与知识库文档；省略字段保留原值，传空串清空。
func (h *Handler) UpdateRecommendationLinks(c *gin.Context) {
	if h.recommendations == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "inspection recommendation service is not enabled")
		return
	}
	var req recommendationLinksRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	rec, err := h.recommendations.UpdateLinks(c.Request.Context(), actorFromContext(c), c.Param("recommendation_id"),
		inspectionapp.UpdateRecommendationLinksInput{
			RunbookTemplateID: req.RunbookTemplateID, KnowledgeDocumentID: req.KnowledgeDocumentID,
		})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, inspectionapp.ToRecommendationDTO(rec))
}

type recommendationEffectRequest struct {
	Status string `json:"status"`
	Note   string `json:"note"`
}

// SubmitRecommendationEffect POST /api/inspections/recommendations/:recommendation_id/effect
// 记录采纳/转执行后的效果验证结论（effective/ineffective/inconclusive）。
func (h *Handler) SubmitRecommendationEffect(c *gin.Context) {
	if h.recommendations == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "inspection recommendation service is not enabled")
		return
	}
	var req recommendationEffectRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	rec, err := h.recommendations.SubmitEffect(c.Request.Context(), actorFromContext(c), c.Param("recommendation_id"),
		inspectionapp.SubmitRecommendationEffectInput{Status: req.Status, Note: req.Note})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, inspectionapp.ToRecommendationDTO(rec))
}
