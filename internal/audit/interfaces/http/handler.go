// Package http 是 Audit 上下文的 HTTP 适配层。
package http

import (
	"context"
	"fmt"
	"time"

	auditapp "github.com/734965549/aiops/internal/audit/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	"github.com/gin-gonic/gin"
)

// Handler 审计查询 HTTP 层。
type Handler struct {
	audits *auditapp.OperationAuditService
}

// NewHandler 构造 Handler。
func NewHandler(audits *auditapp.OperationAuditService) *Handler {
	return &Handler{audits: audits}
}

type auditListQuery struct {
	pagination.Query
	ResourceType string `form:"resource_type"`
	ResourceID   string `form:"resource_id"`
	UserID       string `form:"user_id"`
	Action       string `form:"action"`
	TraceID      string `form:"trace_id"`
}

// ListAudits GET /api/audits
func (h *Handler) ListAudits(c *gin.Context) {
	if h.audits == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "audit service is not enabled")
		return
	}
	var q auditListQuery
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	items, total, err := h.audits.List(c.Request.Context(), auditapp.ListQuery{
		Page: q.Page, PageSize: q.PageSize,
		ResourceType: q.ResourceType, ResourceID: q.ResourceID,
		UserID: q.UserID, Action: q.Action,
		TraceID: q.TraceID,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, pagination.NewResult(items, total, q.Query))
}

// ExportAudits GET /api/audits/export（批次 F6a 服务端全量导出）。
// 流式 keyset 分页无行数硬顶；敏感键掩码与前端展示同一规则。
// 诚实边界：长连接流式响应——中断只得到部分文件；headers 发出后错误无法改状态码，
// 完整性与行数以 audit_export 治理审计为准（导出完成/中断都会写）。
func (h *Handler) ExportAudits(c *gin.Context) {
	if h.audits == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "audit service is not enabled")
		return
	}
	filter := auditapp.ExportCSVFilter{
		ResourceType: c.Query("resource_type"),
		ResourceID:   c.Query("resource_id"),
		UserID:       c.Query("user_id"),
		Action:       c.Query("action"),
		TraceID:      c.Query("trace_id"),
	}
	filename := fmt.Sprintf("audit-export-%s.csv", time.Now().UTC().Format("20060102"))
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", filename))
	c.Status(200)

	rows, streamErr := h.audits.StreamExportCSV(c.Request.Context(), filter, c.Writer)
	if streamErr != nil {
		logger.From(c.Request.Context()).Warn("audit export stream interrupted", logger.Error(streamErr))
	}
	// 治理审计用脱钩 context 写——客户端中断连接不丢"批量数据外发"证据；
	// rows 为实际流出行数，completed=false 表示部分文件。
	h.audits.RecordExportAudit(context.WithoutCancel(c.Request.Context()), c.GetString(middleware.CtxKeyUserID), filter, rows, streamErr)
}

type verifyChainRequest struct {
	MaxEntries int `json:"max_entries"`
}

// VerifyChain POST /api/audits/verify（批次 N3b，app:audits:verify）。
func (h *Handler) VerifyChain(c *gin.Context) {
	if h.audits == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "audit service is not enabled")
		return
	}
	var req verifyChainRequest
	_ = c.ShouldBindJSON(&req)
	result, err := h.audits.VerifyChain(c.Request.Context(), req.MaxEntries)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, result)
}
