package http

import (
	apperr "github.com/734965549/aiops/pkg/errors"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
)

type cascadeDeleteApplicationRequest struct {
	ConfirmText string `json:"confirm_text"`
}

// GetResourceDeletionPrecheck GET /api/assets/resources/:id/deletion-precheck
func (h *Handler) GetResourceDeletionPrecheck(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	out, err := h.assets.GetResourceDeletionPrecheck(c.Request.Context(), c.Param("id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// GetApplicationDeletionPrecheck GET /api/assets/applications/:application_id/deletion-precheck
func (h *Handler) GetApplicationDeletionPrecheck(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	out, err := h.assets.GetApplicationDeletionPrecheck(c.Request.Context(), c.Param("application_id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// CascadeDeleteApplication POST /api/assets/applications/:application_id/cascade-delete
func (h *Handler) CascadeDeleteApplication(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	var req cascadeDeleteApplicationRequest
	_ = c.ShouldBindJSON(&req)
	out, err := h.assets.CascadeDeleteApplication(c.Request.Context(), c.Param("application_id"), actorFromContext(c), req.ConfirmText)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}
