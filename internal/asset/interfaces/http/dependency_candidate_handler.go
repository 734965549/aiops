package http

import (
	assetapp "github.com/734965549/aiops/internal/asset/application"
	"github.com/734965549/aiops/internal/asset/domain"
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

// ListResolutionNegativeSamples GET /api/assets/resolution-negative-samples
// 解析负样本分页（批次 W9a）：运维据此发现 CMDB 登记缺口。
func (h *Handler) ListResolutionNegativeSamples(c *gin.Context) {
	if h.dependencies == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "dependency candidate service is not enabled")
		return
	}
	var q pagination.Query
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	items, total, err := h.dependencies.ListResolutionNegativeSamples(c.Request.Context(), domain.ResolutionNegativeFilter{
		Kind: c.Query("kind"), ReasonCode: c.Query("reason_code"),
		Limit: q.PageSize, Offset: (q.Page - 1) * q.PageSize,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, pagination.NewResult(items, total, q))
}

// ResolutionNegativeStats GET /api/assets/resolution-negative-samples/stats
// 聚合统计视图：按原因分组计数（行数=涉及对象数，occurrences=观测失败次数）。
// kind 查询参数：默认 dependency（W9a 原始语义）；weave_edge 是 W5 编织质量反馈视图。
func (h *Handler) ResolutionNegativeStats(c *gin.Context) {
	if h.dependencies == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "dependency candidate service is not enabled")
		return
	}
	stats, err := h.dependencies.ResolutionNegativeStats(c.Request.Context(), c.Query("kind"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, stats)
}
