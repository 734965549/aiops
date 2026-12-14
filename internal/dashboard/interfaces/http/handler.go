package http

import (
	"strings"

	dashapp "github.com/734965549/aiops/internal/dashboard/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	"github.com/gin-gonic/gin"
)

// Handler Dashboard HTTP 层。
type Handler struct {
	summary *dashapp.SummaryService
	focus   *dashapp.AIFocusService
	trends  *dashapp.TrendsService
}

// NewHandler 构造 Handler。
func NewHandler(summary *dashapp.SummaryService) *Handler {
	return &Handler{summary: summary}
}

// SetFocusService 注入 AI 重点风险服务（批次 W6，可选——nil 时端点降级不可用）。
func (h *Handler) SetFocusService(focus *dashapp.AIFocusService) {
	h.focus = focus
}

// SetTrendsService 注入资源趋势服务（批次 W6 收尾，可选）。
func (h *Handler) SetTrendsService(trends *dashapp.TrendsService) {
	h.trends = trends
}

// dimensionFilterFromQuery 解析全局维度查询参数（adr-global-context-switcher）：
// business_line/environment/cluster 均为可选精确匹配；空不下发语义与无参数一致。
func dimensionFilterFromQuery(c *gin.Context) dashapp.DimensionFilter {
	return dashapp.DimensionFilter{
		BusinessLine: strings.TrimSpace(c.Query("business_line")),
		Environment:  strings.TrimSpace(c.Query("environment")),
		Cluster:      strings.TrimSpace(c.Query("cluster")),
	}
}

// GetSummary GET /api/dashboard/summary
func (h *Handler) GetSummary(c *gin.Context) {
	if h.summary == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "dashboard summary is not enabled")
		return
	}
	out, err := h.summary.GetSummary(c.Request.Context(), c.GetString(middleware.CtxKeyUserID), dimensionFilterFromQuery(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// GetAIFocus GET /api/dashboard/ai-focus（批次 W6）
// 降级语义：无模型/输入失败/解析失败均返回 200 + degraded=true，端点本身不失败。
func (h *Handler) GetAIFocus(c *gin.Context) {
	if h.focus == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "dashboard ai focus is not enabled")
		return
	}
	out, err := h.focus.GetFocus(c.Request.Context(), c.GetString(middleware.CtxKeyUserID), dimensionFilterFromQuery(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// GetResourceTrends GET /api/dashboard/resource-trends（批次 W6 收尾）
func (h *Handler) GetResourceTrends(c *gin.Context) {
	if h.trends == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "dashboard resource trends is not enabled")
		return
	}
	out, err := h.trends.GetResourceTrends(c.Request.Context(), c.GetString(middleware.CtxKeyUserID), dimensionFilterFromQuery(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}
