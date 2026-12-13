// Package http 是 Ticket 上下文的 HTTP 适配层（批次 W2c）。
package http

import (
	"strings"

	"github.com/734965549/aiops/internal/ticket/application"
	"github.com/734965549/aiops/internal/ticket/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	"github.com/gin-gonic/gin"
)

// Handler 工单 HTTP 层。
type Handler struct {
	svc         *application.Service
	summaryModel application.SummaryModelPort
	// 批次 X4：附件删除 write 权限软校验（见 attachments.go）。
	attachmentChecker attachmentWriteChecker
}

func NewHandler(svc *application.Service) *Handler {
	return &Handler{svc: svc}
}

// SetSummaryModel 注入 AI 摘要模型端口（批次 W2d；nil 时端点返回 503）。
func (h *Handler) SetSummaryModel(model application.SummaryModelPort) {
	h.summaryModel = model
}

func actorFromContext(c *gin.Context) application.Actor {
	return application.Actor{
		UserID:      c.GetString(middleware.CtxKeyUserID),
		DisplayName: c.GetString(middleware.CtxKeyUsername),
	}
}

type ticketRequest struct {
	Title       string `json:"title" binding:"required"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Priority    string `json:"priority"`
	AssigneeID  string `json:"assignee_id"`
}

type transitionRequest struct {
	Status string `json:"status" binding:"required"`
}

type assignRequest struct {
	AssigneeID   string `json:"assignee_id" binding:"required"`
	AssigneeName string `json:"assignee_name"`
}

type commentRequest struct {
	Content string `json:"content" binding:"required"`
}

type participantRequest struct {
	UserID      string `json:"user_id" binding:"required"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role" binding:"required"`
}

type linkRequest struct {
	ObjectType string `json:"object_type" binding:"required"`
	ObjectID   string `json:"object_id" binding:"required"`
}

func ticketDTO(t *domain.Ticket) gin.H {
	return gin.H{
		"ticket_id": t.TicketID, "title": t.Title, "description": t.Description,
		"category": string(t.Category), "priority": string(t.Priority), "status": string(t.Status),
		"creator_id": t.CreatorID, "creator_name": t.CreatorName,
		"assignee_id": t.AssigneeID, "assignee_name": t.AssigneeName,
		"resolved_at": t.ResolvedAt, "closed_at": t.ClosedAt,
		"created_at": t.CreatedAt, "updated_at": t.UpdatedAt,
	}
}

func (h *Handler) unavailable(c *gin.Context) bool {
	if h.svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "ticket service is not enabled")
		return true
	}
	return false
}

// CreateTicket POST /api/tickets
func (h *Handler) CreateTicket(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req ticketRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	ticket, err := h.svc.Create(c.Request.Context(), actorFromContext(c), application.TicketInput{
		Title: req.Title, Description: req.Description, Category: req.Category,
		Priority: req.Priority, AssigneeID: req.AssigneeID,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, ticketDTO(ticket))
}

type ticketListQuery struct {
	pagination.Query
	Status     string `form:"status"`
	Category   string `form:"category"`
	Priority   string `form:"priority"`
	AssigneeID string `form:"assignee_id"`
	CreatorID  string `form:"creator_id"`
	Keyword    string `form:"keyword"`
	Mine       string `form:"mine"`
}

// ListTickets GET /api/tickets
func (h *Handler) ListTickets(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var q ticketListQuery
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	filter := domain.Filter{
		Status: q.Status, Category: q.Category, Priority: q.Priority,
		AssigneeID: q.AssigneeID, CreatorID: q.CreatorID, Keyword: q.Keyword,
		Page: q.Page, PageSize: q.PageSize,
	}
	// mine=true 语义：当前用户的创建/负责/参与任一命中。
	if strings.EqualFold(q.Mine, "true") {
		filter.MineUserID = c.GetString(middleware.CtxKeyUserID)
	}
	items, total, err := h.svc.List(c.Request.Context(), filter, c.GetString(middleware.CtxKeyUserID))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	out := make([]gin.H, 0, len(items))
	for i := range items {
		out = append(out, ticketDTO(&items[i]))
	}
	httpx.OK(c, pagination.NewResult(out, total, q.Query))
}

// GetTicket GET /api/tickets/:id —— 聚合详情（工单+参与人+评论+关联）。
func (h *Handler) GetTicket(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	ticket, err := h.svc.Get(ctx, id, c.GetString(middleware.CtxKeyUserID))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	participants, err := h.svc.Participants(ctx, id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	comments, err := h.svc.Comments(ctx, id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	links, err := h.svc.Links(ctx, id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	dto := ticketDTO(ticket)
	dto["participants"] = participants
	dto["comments"] = comments
	dto["links"] = links
	httpx.OK(c, dto)
}

// UpdateTicket PUT /api/tickets/:id
func (h *Handler) UpdateTicket(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req ticketRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	ticket, err := h.svc.Update(c.Request.Context(), actorFromContext(c), c.Param("id"), application.TicketInput{
		Title: req.Title, Description: req.Description, Category: req.Category, Priority: req.Priority,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, ticketDTO(ticket))
}

// TransitionTicket POST /api/tickets/:id/transition
func (h *Handler) TransitionTicket(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req transitionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	ticket, err := h.svc.Transition(c.Request.Context(), actorFromContext(c), c.Param("id"), req.Status)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, ticketDTO(ticket))
}

// AssignTicket POST /api/tickets/:id/assign
func (h *Handler) AssignTicket(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req assignRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	ticket, err := h.svc.Assign(c.Request.Context(), actorFromContext(c), c.Param("id"), req.AssigneeID, req.AssigneeName)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, ticketDTO(ticket))
}

// AddComment POST /api/tickets/:id/comments
func (h *Handler) AddComment(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req commentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	comment, err := h.svc.AddComment(c.Request.Context(), actorFromContext(c), c.Param("id"), req.Content)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, comment)
}

// AddParticipant POST /api/tickets/:id/participants
func (h *Handler) AddParticipant(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req participantRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	if err := h.svc.AddParticipant(c.Request.Context(), actorFromContext(c), c.Param("id"), req.UserID, req.DisplayName, req.Role); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"added": true})
}

// RemoveParticipant DELETE /api/tickets/:id/participants/:user_id?role=
func (h *Handler) RemoveParticipant(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	if err := h.svc.RemoveParticipant(c.Request.Context(), actorFromContext(c), c.Param("id"), c.Param("user_id"), c.Query("role")); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"removed": true})
}

// AddLink POST /api/tickets/:id/links
func (h *Handler) AddLink(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req linkRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	if err := h.svc.AddLink(c.Request.Context(), actorFromContext(c), c.Param("id"), req.ObjectType, req.ObjectID); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"added": true})
}

// RemoveLink DELETE /api/tickets/:id/links/:object_type/:object_id
func (h *Handler) RemoveLink(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	if err := h.svc.RemoveLink(c.Request.Context(), actorFromContext(c), c.Param("id"), c.Param("object_type"), c.Param("object_id")); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"removed": true})
}

// GenerateAISummary POST /api/tickets/:id/ai-summary —— AI 一键摘要（批次 W2d）。
func (h *Handler) GenerateAISummary(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	summary, err := h.svc.GenerateSummary(c.Request.Context(), actorFromContext(c), c.Param("id"), h.summaryModel)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"summary": summary})
}

// GenerateAIPostmortem POST /api/tickets/:id/ai-postmortem —— AI 处理复盘（批次 X3）。
func (h *Handler) GenerateAIPostmortem(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	postmortem, err := h.svc.GeneratePostmortem(c.Request.Context(), actorFromContext(c), c.Param("id"), h.summaryModel)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"postmortem": postmortem})
}
