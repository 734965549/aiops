package http

import (
	assetapp "github.com/734965549/aiops/internal/asset/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
)

type ignoreServiceIdentityRequest struct {
	Reason string `json:"reason"`
}

// ListServiceIdentityCandidates GET /api/assets/service-identity-candidates
func (h *Handler) ListServiceIdentityCandidates(c *gin.Context) {
	if h.serviceIdentities == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "service identity candidate service is not enabled")
		return
	}
	var q pagination.Query
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	items, total, err := h.serviceIdentities.ListCandidates(c.Request.Context(), assetapp.ListServiceIdentityCandidatesQuery{
		Status: c.Query("status"), Keyword: c.Query("keyword"), Page: q.Page, PageSize: q.PageSize,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, pagination.NewResult(items, total, q))
}

// RegisterServiceIdentityCandidate POST /api/assets/service-identity-candidates/:identity_id/register
func (h *Handler) RegisterServiceIdentityCandidate(c *gin.Context) {
	if h.serviceIdentities == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "service identity candidate service is not enabled")
		return
	}
	var req assetapp.RegisterServiceIdentityInput
	_ = c.ShouldBindJSON(&req)
	out, err := h.serviceIdentities.RegisterCandidate(c.Request.Context(), c.Param("identity_id"), actorFromContext(c), req)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// IgnoreServiceIdentityCandidate POST /api/assets/service-identity-candidates/:identity_id/ignore
func (h *Handler) IgnoreServiceIdentityCandidate(c *gin.Context) {
	if h.serviceIdentities == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "service identity candidate service is not enabled")
		return
	}
	var req ignoreServiceIdentityRequest
	_ = c.ShouldBindJSON(&req)
	out, err := h.serviceIdentities.IgnoreCandidate(c.Request.Context(), c.Param("identity_id"), actorFromContext(c), req.Reason)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// VerifyServiceIdentityCandidate POST /api/assets/service-identity-candidates/:identity_id/verify
func (h *Handler) VerifyServiceIdentityCandidate(c *gin.Context) {
	if h.serviceIdentities == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "service identity candidate service is not enabled")
		return
	}
	out, err := h.serviceIdentities.VerifyCandidate(c.Request.Context(), c.Param("identity_id"), actorFromContext(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// DiscoverServiceInventory POST /api/assets/service-identity-candidates/discover-inventory
func (h *Handler) DiscoverServiceInventory(c *gin.Context) {
	if h.serviceIdentities == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "service identity candidate service is not enabled")
		return
	}
	out, err := h.serviceIdentities.DiscoverServiceInventory(c.Request.Context(), actorFromContext(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}
