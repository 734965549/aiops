// Package http 是 Approval 上下文的 HTTP 适配层（批次 W4a）。
package http

import (
	"github.com/734965549/aiops/internal/approval/application"
	"github.com/734965549/aiops/internal/approval/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	"github.com/gin-gonic/gin"
)

// Handler 审批 HTTP 层。
type Handler struct {
	svc *application.Service
}

func NewHandler(svc *application.Service) *Handler {
	return &Handler{svc: svc}
}

func actorFromContext(c *gin.Context) application.Actor {
	return application.Actor{
		UserID:      c.GetString(middleware.CtxKeyUserID),
		DisplayName: c.GetString(middleware.CtxKeyUsername),
	}
}

type submitRequest struct {
	ObjectType  string   `json:"object_type" binding:"required"`
	ObjectID    string   `json:"object_id" binding:"required"`
	Title       string   `json:"title" binding:"required"`
	Reason      string   `json:"reason"`
	RiskLevel   string   `json:"risk_level"`
	ApproverIDs []string `json:"approver_ids"`
}

type decideRequest struct {
	Approve bool   `json:"approve"`
	Comment string `json:"comment"`
}

func requestDTO(r *domain.Request) gin.H {
	steps := make([]gin.H, 0, len(r.Steps))
	for _, st := range r.Steps {
		steps = append(steps, gin.H{
			"step_no": st.StepNo, "approver_id": st.ApproverID, "status": string(st.Status),
			"comment": st.Comment, "decided_by": st.DecidedBy, "decided_at": st.DecidedAt,
		})
	}
	return gin.H{
		"approval_id": r.ApprovalID, "object_type": string(r.ObjectType), "object_id": r.ObjectID,
		"title": r.Title, "reason": r.Reason, "risk_level": string(r.RiskLevel),
		"status": string(r.Status), "current_step": r.CurrentStep,
		"applicant_id": r.ApplicantID, "applicant_name": r.ApplicantName,
		"decided_by": r.DecidedBy, "decided_at": r.DecidedAt, "decision_comment": r.DecisionComment,
		"created_at": r.CreatedAt, "updated_at": r.UpdatedAt, "steps": steps,
	}
}

func (h *Handler) unavailable(c *gin.Context) bool {
	if h.svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "approval service is not enabled")
		return true
	}
	return false
}

// ListApprovals GET /api/approvals
func (h *Handler) ListApprovals(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	query := pagination.Query{}
	if err := c.ShouldBindQuery(&query); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid pagination query")
		return
	}
	query.Normalize()
	filter := application.Filter{
		Status:      c.Query("status"),
		ObjectType:  c.Query("object_type"),
		ObjectID:    c.Query("object_id"),
		Keyword:     c.Query("keyword"),
		Offset:      query.Offset(),
		Limit:       query.PageSize,
	}
	if c.Query("mine") == "true" {
		filter.ApplicantID = actorFromContext(c).UserID
	}
	if c.Query("todo") == "true" {
		filter.ApproverID = actorFromContext(c).UserID
		filter.Status = string(domain.StatusPending)
	}
	items, total, err := h.svc.List(c.Request.Context(), filter)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	out := make([]gin.H, 0, len(items))
	for i := range items {
		out = append(out, requestDTO(&items[i]))
	}
	httpx.OK(c, pagination.NewResult(out, total, query))
}

// SubmitApproval POST /api/approvals
func (h *Handler) SubmitApproval(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req submitRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid submit payload")
		return
	}
	out, err := h.svc.Submit(c.Request.Context(), actorFromContext(c), application.SubmitInput{
		ObjectType: req.ObjectType, ObjectID: req.ObjectID, Title: req.Title,
		Reason: req.Reason, RiskLevel: req.RiskLevel, ApproverIDs: req.ApproverIDs,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, requestDTO(out))
}

// GetApproval GET /api/approvals/:id
func (h *Handler) GetApproval(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	out, err := h.svc.Get(c.Request.Context(), c.Param("id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, requestDTO(out))
}

// DecideApproval POST /api/approvals/:id/decide
func (h *Handler) DecideApproval(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req decideRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid decide payload")
		return
	}
	out, err := h.svc.Decide(c.Request.Context(), actorFromContext(c), c.Param("id"), req.Approve, req.Comment)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, requestDTO(out))
}

// CancelApproval POST /api/approvals/:id/cancel
func (h *Handler) CancelApproval(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	out, err := h.svc.Cancel(c.Request.Context(), actorFromContext(c), c.Param("id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, requestDTO(out))
}
