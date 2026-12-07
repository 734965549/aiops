// Package http Notification 上下文的 Gin 接口层：通道/模板管理、发送记录、测试发送与手动重发。
package http

import (
	"context"
	"time"

	"github.com/734965549/aiops/internal/notification/application"
	"github.com/734965549/aiops/internal/notification/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
)

// Handler Notification HTTP 处理器。
type Handler struct {
	service *application.Service
}

// ctx 包装请求 ctx 并注入操作者（审计链路）。
func (h *Handler) ctx(c *gin.Context) context.Context {
	userID, _ := c.Get("user_id")
	uid, _ := userID.(string)
	return application.WithActor(c.Request.Context(), uid)
}

// NewHandler 构造处理器。
func NewHandler(service *application.Service) *Handler {
	return &Handler{service: service}
}

// --- DTO ---

type channelDTO struct {
	ChannelID      string    `json:"channel_id"`
	Name           string    `json:"name"`
	ChannelType    string    `json:"channel_type"`
	EndpointMasked string    `json:"endpoint_masked"`
	HasEndpoint    bool      `json:"has_endpoint"`
	HasSecret      bool      `json:"has_secret"`
	Enabled        bool      `json:"enabled"`
	TimeoutSeconds int       `json:"timeout_seconds"`
	Description    string    `json:"description"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func toChannelDTO(c *domain.Channel) channelDTO {
	return channelDTO{
		ChannelID: c.ChannelID, Name: c.Name, ChannelType: string(c.ChannelType),
		EndpointMasked: c.MaskedEndpoint(), HasEndpoint: c.Endpoint != "",
		HasSecret: c.SecretRef != "",
		Enabled: c.Enabled, TimeoutSeconds: c.TimeoutSeconds, Description: c.Description,
		CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}

type templateDTO struct {
	TemplateID    string    `json:"template_id"`
	Name          string    `json:"name"`
	ChannelType   string    `json:"channel_type"`
	TitleTemplate string    `json:"title_template"`
	BodyTemplate  string    `json:"body_template"`
	Enabled       bool      `json:"enabled"`
	Description   string    `json:"description"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func toTemplateDTO(t *domain.Template) templateDTO {
	return templateDTO{
		TemplateID: t.TemplateID, Name: t.Name, ChannelType: string(t.ChannelType),
		TitleTemplate: t.TitleTemplate, BodyTemplate: t.BodyTemplate,
		Enabled: t.Enabled, Description: t.Description,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
	}
}

type messageDTO struct {
	MessageID   string     `json:"message_id"`
	ChannelID   string     `json:"channel_id"`
	TemplateID  string     `json:"template_id"`
	Receiver    string     `json:"receiver"`
	Title       string     `json:"title"`
	Content     string     `json:"content"`
	Status      string     `json:"status"`
	Attempts    int        `json:"attempts"`
	LastError   string     `json:"last_error"`
	SourceType  string     `json:"source_type"`
	SourceID    string     `json:"source_id"`
	SentAt      *time.Time `json:"sent_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

func toMessageDTO(m *domain.Message) messageDTO {
	return messageDTO{
		MessageID: m.MessageID, ChannelID: m.ChannelID, TemplateID: m.TemplateID,
		Receiver: m.Receiver, Title: m.Title, Content: m.Content,
		Status: string(m.Status), Attempts: m.Attempts, LastError: m.LastError,
		SourceType: m.SourceType, SourceID: m.SourceID,
		SentAt: m.SentAt, CreatedAt: m.CreatedAt,
	}
}

// --- 通道端点 ---

type createChannelRequest struct {
	Name           string `json:"name"`
	ChannelType    string `json:"channel_type"`
	Endpoint       string `json:"endpoint"`
	SecretRef      string `json:"secret_ref"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	Description    string `json:"description"`
}

func (h *Handler) CreateChannel(c *gin.Context) {
	var req createChannelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid create channel request")
		return
	}
	out, err := h.service.CreateChannel(h.ctx(c), application.CreateChannelInput{
		Name: req.Name, ChannelType: req.ChannelType, Endpoint: req.Endpoint,
		SecretRef: req.SecretRef, TimeoutSeconds: req.TimeoutSeconds, Description: req.Description,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, toChannelDTO(out))
}

type channelListQuery struct {
	pagination.Query
	ChannelType string `form:"channel_type"`
}

func (h *Handler) ListChannels(c *gin.Context) {
	var q channelListQuery
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	result := h.service.ListChannels(h.ctx(c), domain.ChannelFilter{
		ChannelType: q.ChannelType, Keyword: q.Keyword,
		Page: q.Page, PageSize: q.PageSize,
	})
	items := make([]channelDTO, 0)
	for _, item := range result.Items {
		items = append(items, toChannelDTO(item))
	}
	httpx.OK(c, gin.H{"items": items, "total": result.Total, "page": q.Page, "page_size": q.PageSize})
}

type updateChannelRequest struct {
	Name           string `json:"name"`
	Endpoint       string `json:"endpoint"`
	SecretRef      string `json:"secret_ref"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	Description    string `json:"description"`
}

func (h *Handler) UpdateChannel(c *gin.Context) {
	var req updateChannelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid update channel request")
		return
	}
	out, err := h.service.UpdateChannel(h.ctx(c), c.Param("channel_id"), application.UpdateChannelInput{
		Name: req.Name, Endpoint: req.Endpoint, SecretRef: req.SecretRef,
		TimeoutSeconds: req.TimeoutSeconds, Description: req.Description,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, toChannelDTO(out))
}

func (h *Handler) EnableChannel(c *gin.Context)  { h.setChannelEnabled(c, true) }
func (h *Handler) DisableChannel(c *gin.Context) { h.setChannelEnabled(c, false) }

func (h *Handler) setChannelEnabled(c *gin.Context, enabled bool) {
	out, err := h.service.SetChannelEnabled(h.ctx(c), c.Param("channel_id"), enabled)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, toChannelDTO(out))
}

// TestSendChannel 通道连通性测试发送（app:notifications:send）。
func (h *Handler) TestSendChannel(c *gin.Context) {
	out, err := h.service.TestSend(h.ctx(c), c.Param("channel_id"))
	if out == nil && err != nil {
		httpx.Fail(c, err)
		return
	}
	// 发送失败仍返回记录（语义可见），错误经状态呈现；仅记录未创建时才算请求失败。
	httpx.OK(c, toMessageDTO(out))
}

// --- 模板端点 ---

type saveTemplateRequest struct {
	Name          string `json:"name"`
	ChannelType   string `json:"channel_type"`
	TitleTemplate string `json:"title_template"`
	BodyTemplate  string `json:"body_template"`
	Description   string `json:"description"`
}

func (h *Handler) CreateTemplate(c *gin.Context) {
	var req saveTemplateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid create template request")
		return
	}
	out, err := h.service.CreateTemplate(h.ctx(c), application.SaveTemplateInput{
		Name: req.Name, ChannelType: req.ChannelType,
		TitleTemplate: req.TitleTemplate, BodyTemplate: req.BodyTemplate, Description: req.Description,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, toTemplateDTO(out))
}

type templateListQuery struct {
	pagination.Query
	ChannelType string `form:"channel_type"`
}

func (h *Handler) ListTemplates(c *gin.Context) {
	var q templateListQuery
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	result := h.service.ListTemplates(h.ctx(c), domain.TemplateFilter{
		ChannelType: q.ChannelType, Keyword: q.Keyword,
		Page: q.Page, PageSize: q.PageSize,
	})
	items := make([]templateDTO, 0)
	for _, item := range result.Items {
		items = append(items, toTemplateDTO(item))
	}
	httpx.OK(c, gin.H{"items": items, "total": result.Total, "page": q.Page, "page_size": q.PageSize})
}

func (h *Handler) UpdateTemplate(c *gin.Context) {
	var req saveTemplateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid update template request")
		return
	}
	out, err := h.service.UpdateTemplate(h.ctx(c), c.Param("template_id"), application.SaveTemplateInput{
		Name: req.Name, ChannelType: req.ChannelType,
		TitleTemplate: req.TitleTemplate, BodyTemplate: req.BodyTemplate, Description: req.Description,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, toTemplateDTO(out))
}

func (h *Handler) EnableTemplate(c *gin.Context)  { h.setTemplateEnabled(c, true) }
func (h *Handler) DisableTemplate(c *gin.Context) { h.setTemplateEnabled(c, false) }

func (h *Handler) setTemplateEnabled(c *gin.Context, enabled bool) {
	out, err := h.service.SetTemplateEnabled(h.ctx(c), c.Param("template_id"), enabled)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, toTemplateDTO(out))
}

// --- 发送记录端点 ---

type messageListQuery struct {
	pagination.Query
	ChannelID  string `form:"channel_id"`
	Status     string `form:"status"`
	SourceType string `form:"source_type"`
}

func (h *Handler) ListMessages(c *gin.Context) {
	var q messageListQuery
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	result := h.service.ListMessages(h.ctx(c), domain.MessageFilter{
		ChannelID: q.ChannelID, Status: q.Status, SourceType: q.SourceType,
		Page: q.Page, PageSize: q.PageSize,
	})
	items := make([]messageDTO, 0)
	for _, item := range result.Items {
		items = append(items, toMessageDTO(item))
	}
	httpx.OK(c, gin.H{"items": items, "total": result.Total, "page": q.Page, "page_size": q.PageSize})
}

// ResendMessage 手动重发失败记录（app:notifications:send）。
func (h *Handler) ResendMessage(c *gin.Context) {
	out, err := h.service.Resend(h.ctx(c), c.Param("message_id"))
	if out == nil && err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, toMessageDTO(out))
}
