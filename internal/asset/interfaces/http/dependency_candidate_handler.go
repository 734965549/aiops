package http

import (
	assetapp "github.com/734965549/aiops/internal/asset/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
)

type rejectDependencyCandidateRequest struct {
	Reason string `json:"reason"`
}

// ListDependencyCandidates GET /api/assets/dependency-candidates
func (h *Handler) ListDependencyCandidates(c *gin.Context) {
	if h.dependencies == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "dependency candidate service is not enabled")
		return
	}
	var q pagination.Query
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	items, total, err := h.dependencies.ListCandidates(c.Request.Context(), assetapp.ListDependencyCandidatesQuery{
		ApplicationID: c.Query("application_id"), Status: c.Query("status"), TargetResourceID: c.Query("target_resource_id"),
		Page: q.Page, PageSize: q.PageSize,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, pagination.NewResult(items, total, q))
}

// ConfirmDependencyCandidate POST /api/assets/dependency-candidates/:candidate_id/confirm
func (h *Handler) ConfirmDependencyCandidate(c *gin.Context) {
	if h.dependencies == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "dependency candidate service is not enabled")
		return
	}
	out, err := h.dependencies.ConfirmCandidate(c.Request.Context(), c.Param("candidate_id"), actorFromContext(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// RejectDependencyCandidate POST /api/assets/dependency-candidates/:candidate_id/reject
func (h *Handler) RejectDependencyCandidate(c *gin.Context) {
	if h.dependencies == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "dependency candidate service is not enabled")
		return
	}
	var req rejectDependencyCandidateRequest
	_ = c.ShouldBindJSON(&req)
	out, err := h.dependencies.RejectCandidate(c.Request.Context(), c.Param("candidate_id"), actorFromContext(c), req.Reason)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}
