package http

import (
	assetapp "github.com/734965549/aiops/internal/asset/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
)

func (h *Handler) automationService() *assetapp.ServiceIdentityAutomationService {
	if h == nil {
		return nil
	}
	return h.identityAutomation
}

// EvaluateServiceIdentityAutomation POST /api/assets/service-identity-candidates/:identity_id/auto-evaluate
func (h *Handler) EvaluateServiceIdentityAutomation(c *gin.Context) {
	svc := h.automationService()
	if svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "service identity automation is not enabled")
		return
	}
	out, err := svc.EvaluateAndRegisterCandidate(c.Request.Context(), c.Param("identity_id"), actorFromContext(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// ListServiceIdentityAutomationBatches GET /api/assets/service-identity-automation-batches
func (h *Handler) ListServiceIdentityAutomationBatches(c *gin.Context) {
	svc := h.automationService()
	if svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "service identity automation is not enabled")
		return
	}
	var q pagination.Query
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	items, total, err := svc.ListBatches(c.Request.Context(), q.Page, q.PageSize)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, pagination.NewResult(items, total, q))
}

// RollbackServiceIdentityAutomation POST /api/assets/service-identity-automation-batches/:batch_id/rollback
func (h *Handler) RollbackServiceIdentityAutomation(c *gin.Context) {
	svc := h.automationService()
	if svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "service identity automation is not enabled")
		return
	}
	out, err := svc.RollbackBatch(c.Request.Context(), c.Param("batch_id"), actorFromContext(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// BulkRollbackServiceIdentityAutomation POST /api/assets/service-identity-automation-batches/rollback-bulk
// 批量回滚：逐批独立成败，body {"batch_ids": [...]}，最多 50 批。
func (h *Handler) BulkRollbackServiceIdentityAutomation(c *gin.Context) {
	svc := h.automationService()
	if svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "service identity automation is not enabled")
		return
	}
	var body struct {
		BatchIDs []string `json:"batch_ids"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || len(body.BatchIDs) == 0 {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "batch_ids is required")
		return
	}
	out, err := svc.RollbackBatches(c.Request.Context(), body.BatchIDs, actorFromContext(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}
