package http

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
)

// 批次 W10c：根因人工确认端点（P0-3 遗留）。
// 语义边界入契约：confirmed 分类状态机属证据自动判定，人工确认是独立治理维度。

type rcConfirmRequest struct {
	RootCauseCode      string   `json:"root_cause_code"`
	RootCauseStatement string   `json:"root_cause_statement"`
	EvidenceRefs       []string `json:"evidence_refs"`
	Note               string   `json:"note"`
}

// ConfirmRootCause POST /api/ai/alerts/:alert_id/root-cause-confirmations
func (h *Handler) ConfirmRootCause(c *gin.Context) {
	if h.rcConfirmations == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "root cause confirmation is not enabled")
		return
	}
	var req rcConfirmRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	userID := c.GetString(middleware.CtxKeyUserID)
	userName := c.GetString(middleware.CtxKeyUsername)
	out, err := h.rcConfirmations.Confirm(c.Request.Context(), userID, userName, c.Param("alert_id"), application.RCConfirmInput{
		RootCauseCode: req.RootCauseCode, RootCauseStatement: req.RootCauseStatement,
		EvidenceRefs: req.EvidenceRefs, Note: req.Note,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// ListRootCauseConfirmations GET /api/ai/alerts/:alert_id/root-cause-confirmations
func (h *Handler) ListRootCauseConfirmations(c *gin.Context) {
	if h.rcConfirmations == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "root cause confirmation is not enabled")
		return
	}
	userID := c.GetString(middleware.CtxKeyUserID)
	includeRevoked := strings.EqualFold(c.Query("include_revoked"), "true")
	out, err := h.rcConfirmations.List(c.Request.Context(), userID, c.Param("alert_id"), includeRevoked)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"items": out})
}

// RevokeRootCauseConfirmation POST /api/ai/root-cause-confirmations/:confirmation_id/revoke
func (h *Handler) RevokeRootCauseConfirmation(c *gin.Context) {
	if h.rcConfirmations == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "root cause confirmation is not enabled")
		return
	}
	userID := c.GetString(middleware.CtxKeyUserID)
	if err := h.rcConfirmations.Revoke(c.Request.Context(), userID, c.Param("confirmation_id")); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"revoked": true})
}
