// Package http 是 Knowledge 上下文的 HTTP 适配层（批次 N4b）。
package http

import (
	"strings"

	knowledgeapp "github.com/734965549/aiops/internal/knowledge/application"
	"github.com/734965549/aiops/internal/knowledge/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	"github.com/gin-gonic/gin"
)

// Handler 知识库 HTTP 层。
type Handler struct {
	docs *knowledgeapp.DocumentService
}

func NewHandler(docs *knowledgeapp.DocumentService) *Handler {
	return &Handler{docs: docs}
}

func actorFromContext(c *gin.Context) knowledgeapp.Actor {
	return knowledgeapp.Actor{
		UserID:      c.GetString(middleware.CtxKeyUserID),
		DisplayName: c.GetString(middleware.CtxKeyUsername),
	}
}

type entityRefDTO struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type documentRequest struct {
	Title         string         `json:"title" binding:"required"`
	Summary       string         `json:"summary"`
	ContentMD     string         `json:"content_md"`
	Category      string         `json:"category"`
	Tags          []string       `json:"tags"`
	Entities      []entityRefDTO `json:"entities"`
	ChangeSummary string         `json:"change_summary"`
}

func toInput(req documentRequest) knowledgeapp.DocumentInput {
	entities := make([]domain.EntityRef, 0, len(req.Entities))
	for _, e := range req.Entities {
		entities = append(entities, domain.EntityRef{Type: strings.ToLower(strings.TrimSpace(e.Type)), ID: strings.TrimSpace(e.ID)})
	}
	return knowledgeapp.DocumentInput{
		Title: req.Title, Summary: req.Summary, ContentMD: req.ContentMD,
		Category: req.Category, Tags: req.Tags, Entities: entities, ChangeSummary: req.ChangeSummary,
	}
}

// CreateDocument POST /api/knowledge/documents
func (h *Handler) CreateDocument(c *gin.Context) {
	if h.docs == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "knowledge service is not enabled")
		return
	}
	var req documentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	doc, err := h.docs.Create(c.Request.Context(), actorFromContext(c), toInput(req))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, doc)
}

// UpdateDocument PUT /api/knowledge/documents/:document_id
func (h *Handler) UpdateDocument(c *gin.Context) {
	if h.docs == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "knowledge service is not enabled")
		return
	}
	var req documentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	doc, err := h.docs.Update(c.Request.Context(), actorFromContext(c), c.Param("document_id"), toInput(req))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, doc)
}

// GetDocument GET /api/knowledge/documents/:document_id
func (h *Handler) GetDocument(c *gin.Context) {
	if h.docs == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "knowledge service is not enabled")
		return
	}
	doc, err := h.docs.Get(c.Request.Context(), c.Param("document_id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, doc)
}

type documentListQuery struct {
	pagination.Query
	Status   string `form:"status"`
	Keyword  string `form:"keyword"`
	Tag      string `form:"tag"`
	Category string `form:"category"`
}

// ListDocuments GET /api/knowledge/documents
func (h *Handler) ListDocuments(c *gin.Context) {
	if h.docs == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "knowledge service is not enabled")
		return
	}
	var q documentListQuery
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	items, total, err := h.docs.List(c.Request.Context(), domain.DocumentFilter{
		Status: q.Status, Keyword: q.Keyword, Tag: q.Tag, Category: q.Category,
		Limit: q.PageSize, Offset: (q.Page - 1) * q.PageSize,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, pagination.NewResult(items, total, q.Query))
}

// ListVersions GET /api/knowledge/documents/:document_id/versions
func (h *Handler) ListVersions(c *gin.Context) {
	if h.docs == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "knowledge service is not enabled")
		return
	}
	versions, err := h.docs.ListVersions(c.Request.Context(), c.Param("document_id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, versions)
}

type transitionRequest struct {
	Target string `json:"target" binding:"required"`
}

// TransitionDocument POST /api/knowledge/documents/:document_id/transition
func (h *Handler) TransitionDocument(c *gin.Context) {
	if h.docs == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "knowledge service is not enabled")
		return
	}
	var req transitionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	target := domain.Status(strings.ToLower(strings.TrimSpace(req.Target)))
	if !target.IsValid() {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid target status")
		return
	}
	doc, err := h.docs.TransitionStatus(c.Request.Context(), actorFromContext(c), c.Param("document_id"), target)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, doc)
}

type feedbackRequest struct {
	Useful bool `json:"useful"`
}

// SubmitFeedback POST /api/knowledge/documents/:document_id/feedback
// 有效性反馈（批次 W8a）：仅 published 文档接受；计数原子累加，无用户级去重（契约声明）。
func (h *Handler) SubmitFeedback(c *gin.Context) {
	if h.docs == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "knowledge service is not enabled")
		return
	}
	var req feedbackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	if err := h.docs.SubmitFeedback(c.Request.Context(), actorFromContext(c), c.Param("document_id"), req.Useful); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"document_id": c.Param("document_id")})
}

type categoryRequest struct {
	Name        string `json:"name" binding:"required"`
	Description string `json:"description"`
	SortOrder   int    `json:"sort_order"`
}

// CreateCategory POST /api/knowledge/categories
func (h *Handler) CreateCategory(c *gin.Context) {
	if h.docs == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "knowledge service is not enabled")
		return
	}
	var req categoryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	category, err := h.docs.CreateCategory(c.Request.Context(), actorFromContext(c), req.Name, req.Description, req.SortOrder)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, category)
}

// ListCategories GET /api/knowledge/categories
func (h *Handler) ListCategories(c *gin.Context) {
	if h.docs == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "knowledge service is not enabled")
		return
	}
	enabledOnly := c.Query("enabled_only") != "false"
	items, err := h.docs.ListCategories(c.Request.Context(), enabledOnly)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"items": items})
}
