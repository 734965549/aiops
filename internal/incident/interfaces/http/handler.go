// Package http 是 Incident 上下文的 HTTP 适配层（批次 W3b/c）。
package http

import (
	"github.com/734965549/aiops/internal/incident/application"
	"github.com/734965549/aiops/internal/incident/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	"github.com/gin-gonic/gin"
)

// Handler 事件 HTTP 层。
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

type incidentRequest struct {
	Title       string `json:"title" binding:"required"`
	Summary     string `json:"summary"`
	Severity    string `json:"severity"`
	ImpactScope string `json:"impact_scope"`
	CommanderID string `json:"commander_id"`
}

type escalateRequest struct {
	AlertID       string `json:"alert_id" binding:"required"`
	AlertName     string `json:"alert_name"`
	AlertSeverity string `json:"alert_severity"`
}

type transitionRequest struct {
	Status string `json:"status" binding:"required"`
}

type textRecordRequest struct {
	Content string `json:"content" binding:"required"`
}

type postmortemRequest struct {
	Conclusion  string `json:"conclusion" binding:"required"`
	ActionItems string `json:"action_items"`
}

type linkRequest struct {
	ObjectType string `json:"object_type" binding:"required"`
	ObjectID   string `json:"object_id" binding:"required"`
}

func incidentDTO(i *domain.Incident) gin.H {
	return gin.H{
		"incident_id": i.IncidentID, "title": i.Title, "summary": i.Summary,
		"severity": string(i.Severity), "impact_scope": i.ImpactScope, "status": string(i.Status),
		"commander_id": i.CommanderID, "commander_name": i.CommanderName,
		"root_cause": i.RootCause, "resolution_summary": i.ResolutionSummary,
		"postmortem_conclusion": i.PostmortemConclusion, "postmortem_action_items": i.PostmortemActionItems,
		"postmortem_at": i.PostmortemAt, "resolved_at": i.ResolvedAt,
		"creator_id": i.CreatorID, "creator_name": i.CreatorName,
		"created_at": i.CreatedAt, "updated_at": i.UpdatedAt,
	}
}

func (h *Handler) unavailable(c *gin.Context) bool {
	if h.svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "incident service is not enabled")
		return true
	}
	return false
}

// CreateIncident POST /api/incidents
func (h *Handler) CreateIncident(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req incidentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	incident, err := h.svc.Create(c.Request.Context(), actorFromContext(c), application.IncidentInput{
		Title: req.Title, Summary: req.Summary, Severity: req.Severity,
		ImpactScope: req.ImpactScope, CommanderID: req.CommanderID,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, incidentDTO(incident))
}

// EscalateAlert POST /api/incidents/escalate —— 告警升格事件。
func (h *Handler) EscalateAlert(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req escalateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	incident, err := h.svc.EscalateAlert(c.Request.Context(), actorFromContext(c), req.AlertID, req.AlertName, req.AlertSeverity)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, incidentDTO(incident))
}

type incidentListQuery struct {
	pagination.Query
	Status   string `form:"status"`
	Severity string `form:"severity"`
	Keyword  string `form:"keyword"`
}

// ListIncidents GET /api/incidents
func (h *Handler) ListIncidents(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var q incidentListQuery
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	items, total, err := h.svc.List(c.Request.Context(), domain.Filter{
		Status: q.Status, Severity: q.Severity, Keyword: q.Keyword,
		Page: q.Page, PageSize: q.PageSize,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	out := make([]gin.H, 0, len(items))
	for i := range items {
		out = append(out, incidentDTO(&items[i]))
	}
	httpx.OK(c, pagination.NewResult(out, total, q.Query))
}

// GetIncident GET /api/incidents/:id —— 聚合详情（事件+关联+时间线）。
func (h *Handler) GetIncident(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	incident, err := h.svc.Get(ctx, id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	links, err := h.svc.Links(ctx, id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	timeline, err := h.svc.Timeline(ctx, id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	dto := incidentDTO(incident)
	dto["links"] = links
	dto["timeline"] = timeline
	httpx.OK(c, dto)
}

// UpdateIncident PUT /api/incidents/:id
func (h *Handler) UpdateIncident(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req incidentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	incident, err := h.svc.Update(c.Request.Context(), actorFromContext(c), c.Param("id"), application.IncidentInput{
		Title: req.Title, Summary: req.Summary, Severity: req.Severity,
		ImpactScope: req.ImpactScope, CommanderID: req.CommanderID,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, incidentDTO(incident))
}

// TransitionIncident POST /api/incidents/:id/transition
func (h *Handler) TransitionIncident(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req transitionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	incident, err := h.svc.Transition(c.Request.Context(), actorFromContext(c), c.Param("id"), req.Status)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, incidentDTO(incident))
}

// RecordRootCause POST /api/incidents/:id/root-cause
func (h *Handler) RecordRootCause(c *gin.Context) {
	h.recordText(c, true)
}

// RecordResolution POST /api/incidents/:id/resolution
func (h *Handler) RecordResolution(c *gin.Context) {
	h.recordText(c, false)
}

func (h *Handler) recordText(c *gin.Context, isRootCause bool) {
	if h.unavailable(c) {
		return
	}
	var req textRecordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	var incident *domain.Incident
	var err error
	if isRootCause {
		incident, err = h.svc.RecordRootCause(c.Request.Context(), actorFromContext(c), c.Param("id"), req.Content)
	} else {
		incident, err = h.svc.RecordResolution(c.Request.Context(), actorFromContext(c), c.Param("id"), req.Content)
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, incidentDTO(incident))
}

// PublishPostmortem POST /api/incidents/:id/postmortem
func (h *Handler) PublishPostmortem(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req postmortemRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	incident, err := h.svc.PublishPostmortem(c.Request.Context(), actorFromContext(c), c.Param("id"), req.Conclusion, req.ActionItems)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, incidentDTO(incident))
}

// CreateKnowledgeDraft POST /api/incidents/:id/knowledge-draft
func (h *Handler) CreateKnowledgeDraft(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	docID, err := h.svc.CreateKnowledgeDraft(c.Request.Context(), actorFromContext(c), c.Param("id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"document_id": docID})
}

// AddLink POST /api/incidents/:id/links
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

// RemoveLink DELETE /api/incidents/:id/links/:object_type/:object_id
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
