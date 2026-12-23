package http

import (
	"context"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/toolgateway"
	identityapp "github.com/734965549/aiops/internal/identity/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	"github.com/gin-gonic/gin"
)

type Gateway interface {
	Validate(ctx context.Context, req toolgateway.ToolRequest) (*toolgateway.ToolResponse, error)
	Invoke(ctx context.Context, providerID string, req toolgateway.ToolRequest) (*toolgateway.ToolResponse, error)
}

// ProviderManager 是 provider 管理用例端口（持久化 + 运行时同步）。
type ProviderManager interface {
	ListProviders(ctx context.Context) ([]toolgateway.ProviderPublic, error)
	UpsertProvider(ctx context.Context, in aiapp.UpsertProviderInput) error
	DeleteProvider(ctx context.Context, providerID string) error
	TestProvider(ctx context.Context, providerID string) (*toolgateway.ProbeResult, error)
}

type Authorizer interface {
	Authorize(ctx context.Context, input identityapp.AuthorizationInput) (*identityapp.AuthorizationResult, error)
}

type Handler struct {
	gateway         Gateway
	providers       ProviderManager
	authorizer      Authorizer
	analyze         *aiapp.AnalyzeService
	audit           aiapp.AuditRecorder
	rcConfirmations *aiapp.RootCauseConfirmationService
	alertCluster    *aiapp.AlertClusterService
}

// SetRCConfirmations 注入根因人工确认服务（批次 W10a）；nil 时端点 503 降级。
func (h *Handler) SetRCConfirmations(svc *aiapp.RootCauseConfirmationService) {
	h.rcConfirmations = svc
}

// SetAlertClusterService 注入多告警聚合与爆炸半径分析服务；nil 时端点 503。
func (h *Handler) SetAlertClusterService(svc *aiapp.AlertClusterService) {
	h.alertCluster = svc
}

func NewHandler(gateway Gateway, providers ProviderManager, authorizer Authorizer, analyze *aiapp.AnalyzeService, audit aiapp.AuditRecorder) *Handler {
	if audit == nil {
		audit = aiapp.NoopAuditRecorder{}
	}
	return &Handler{gateway: gateway, providers: providers, authorizer: authorizer, analyze: analyze, audit: audit}
}

type providerRequest struct {
	ID                  string            `json:"id" binding:"required"`
	Name                string            `json:"name" binding:"required"`
	Type                string            `json:"type" binding:"required"`
	BaseURL             string            `json:"base_url" binding:"required"`
	Model               string            `json:"model"`
	APIKey              string            `json:"api_key"`
	TimeoutMS           int64             `json:"timeout_ms"`
	Headers             map[string]string `json:"headers"`
	Enabled             bool              `json:"enabled"`
	Description         string            `json:"description"`
	ReasoningEffort     string            `json:"reasoning_effort"`
	VisionEnabled       bool              `json:"vision_enabled"`
	ContextWindowTokens int               `json:"context_window_tokens"`
	MaxOutputTokens     int               `json:"max_output_tokens"`
}

type providerListItem struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	Type                string            `json:"type"`
	BaseURL             string            `json:"base_url"`
	Model               string            `json:"model"`
	HasAPIKey           bool              `json:"has_api_key"`
	TimeoutMS           int64             `json:"timeout_ms"`
	Headers             map[string]string `json:"headers"`
	Enabled             bool              `json:"enabled"`
	Description         string            `json:"description"`
	ReasoningEffort     string            `json:"reasoning_effort"`
	VisionEnabled       bool              `json:"vision_enabled"`
	ContextWindowTokens int               `json:"context_window_tokens"`
	MaxOutputTokens     int               `json:"max_output_tokens"`
	// 最近一次连通性探测（0106，验收 9.7.16 健康状态列）：
	// last_probe_at 为 unix 秒、0 表示从未探测（此时 ok/detail/latency 无意义）；
	// detail 为脱敏错误类别，前端可直显。
	LastProbeAt        int64  `json:"last_probe_at"`
	LastProbeOK        bool   `json:"last_probe_ok"`
	LastProbeDetail    string `json:"last_probe_detail"`
	LastProbeLatencyMS int64  `json:"last_probe_latency_ms"`
}

func maskProviderForList(p toolgateway.ProviderPublic) providerListItem {
	return providerListItem{
		ID:                  p.ID,
		Name:                p.Name,
		Type:                string(p.Type),
		BaseURL:             p.BaseURL,
		Model:               p.Model,
		HasAPIKey:           p.HasAPIKey,
		TimeoutMS:           p.TimeoutMS,
		Headers:             p.Headers,
		Enabled:             p.Enabled,
		Description:         p.Description,
		ReasoningEffort:     p.ReasoningEffort,
		VisionEnabled:       p.VisionEnabled,
		ContextWindowTokens: p.ContextWindowTokens,
		MaxOutputTokens:     p.MaxOutputTokens,
		LastProbeAt:         p.LastProbeAt,
		LastProbeOK:         p.LastProbeOK,
		LastProbeDetail:     p.LastProbeDetail,
		LastProbeLatencyMS:  p.LastProbeLatencyMS,
	}
}

func (h *Handler) ListProviders(c *gin.Context) {
	if h.providers == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "ai provider service is not configured")
		return
	}
	providers, err := h.providers.ListProviders(c.Request.Context())
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	out := make([]providerListItem, 0, len(providers))
	for _, p := range providers {
		out = append(out, maskProviderForList(p))
	}
	httpx.OK(c, out)
}

func (h *Handler) UpsertProvider(c *gin.Context) {
	if h.providers == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "ai provider service is not configured")
		return
	}
	var req providerRequest
	if err := httpx.BindJSON(c, &req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid provider request")
		return
	}
	err := h.providers.UpsertProvider(c.Request.Context(), aiapp.UpsertProviderInput{
		ID: req.ID, Name: req.Name, Type: req.Type, BaseURL: req.BaseURL, Model: req.Model,
		APIKey: req.APIKey, TimeoutMS: req.TimeoutMS, Headers: req.Headers,
		Enabled: req.Enabled, Description: req.Description, ReasoningEffort: req.ReasoningEffort, VisionEnabled: req.VisionEnabled,
		ContextWindowTokens: req.ContextWindowTokens,
		MaxOutputTokens:     req.MaxOutputTokens,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	auditFields := toolgateway.ProviderConfig{
		ID: strings.TrimSpace(req.ID), Name: req.Name, Type: toolgateway.ProviderType(req.Type),
		BaseURL: req.BaseURL, Model: req.Model, APIKey: strings.TrimSpace(req.APIKey),
		TimeoutMS: req.TimeoutMS, Headers: req.Headers, Enabled: req.Enabled, Description: req.Description,
	}.AuditFields()
	logger.From(c.Request.Context()).Info("ai provider upserted",
		logger.String("actor_user_id", c.GetString(middleware.CtxKeyUserID)),
		logger.Any("provider", auditFields),
	)
	// Provider 承载模型凭据与流量入口，其变更必须可追溯到操作者（payload 已脱敏，不含 api_key）。
	_ = h.audit.Record(c.Request.Context(), aiapp.AuditRecord{
		ResourceType: "ai",
		ResourceID:   strings.TrimSpace(req.ID),
		Action:       aiapp.AuditProviderUpsert,
		UserID:       c.GetString(middleware.CtxKeyUserID),
		Payload:      auditFields,
	})
	httpx.OK(c, gin.H{"updated": true})
}

// TestProvider POST /api/ai/providers/:id/test（W3a）
func (h *Handler) TestProvider(c *gin.Context) {
	if h.providers == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "ai provider service is not enabled")
		return
	}
	result, err := h.providers.TestProvider(c.Request.Context(), c.Param("id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, result)
}

func (h *Handler) DeleteProvider(c *gin.Context) {
	if h.providers == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "ai provider service is not configured")
		return
	}
	id := c.Param("id")
	if err := h.providers.DeleteProvider(c.Request.Context(), id); err != nil {
		httpx.Fail(c, err)
		return
	}
	logger.From(c.Request.Context()).Info("ai provider deleted",
		logger.String("actor_user_id", c.GetString(middleware.CtxKeyUserID)),
		logger.String("provider_id", id),
	)
	_ = h.audit.Record(c.Request.Context(), aiapp.AuditRecord{
		ResourceType: "ai",
		ResourceID:   strings.TrimSpace(id),
		Action:       aiapp.AuditProviderDelete,
		UserID:       c.GetString(middleware.CtxKeyUserID),
		Payload:      map[string]any{"provider_id": strings.TrimSpace(id)},
	})
	httpx.OK(c, gin.H{"deleted": true})
}

type invokeRequest struct {
	ProviderID string         `json:"provider_id" binding:"required"`
	ToolCode   string         `json:"tool_code" binding:"required"`
	Resource   string         `json:"resource"`
	Action     string         `json:"action"`
	OwnerID    string         `json:"owner_id"`
	Dept       string         `json:"dept"`
	Team       string         `json:"team"`
	Region     string         `json:"region"`
	Tags       []string       `json:"tags"`
	Confirmed  bool           `json:"confirmed"`
	Payload    map[string]any `json:"payload"`
}

func (h *Handler) Invoke(c *gin.Context) {
	if h.gateway == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "ai gateway is not configured")
		return
	}
	var req invokeRequest
	if err := httpx.BindJSON(c, &req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid invoke request")
		return
	}
	userID := c.GetString(middleware.CtxKeyUserID)
	resp, err := h.gateway.Invoke(c.Request.Context(), req.ProviderID, toolgateway.ToolRequest{UserID: userID, ToolCode: req.ToolCode, Resource: req.Resource, Action: req.Action, OwnerID: req.OwnerID, Dept: req.Dept, Team: req.Team, Region: req.Region, Tags: req.Tags, Confirmed: req.Confirmed, Payload: req.Payload})
	if err != nil {
		h.recordToolInvokeAudit(c, req, userID, "failure", err.Error())
		httpx.Fail(c, err)
		return
	}
	// allowed=false 是业务拒绝（权限不足、缺少确认等），不是调用成功；
	// 审计 result 必须区分，否则拒绝事件在审计中心与成功调用不可区分。
	if resp != nil && !resp.Allowed {
		h.recordToolInvokeAudit(c, req, userID, "denied", resp.Reason)
	} else {
		h.recordToolInvokeAudit(c, req, userID, "success", "")
	}
	httpx.OK(c, resp)
}

func (h *Handler) recordToolInvokeAudit(c *gin.Context, req invokeRequest, userID, result, errMsg string) {
	if h == nil || h.audit == nil {
		return
	}
	payload := map[string]any{
		"provider_id": req.ProviderID,
		"tool_code":   req.ToolCode,
		"resource":    req.Resource,
		"action":      req.Action,
		"result":      result,
	}
	if errMsg != "" {
		payload["error"] = errMsg
	}
	_ = h.audit.Record(c.Request.Context(), aiapp.AuditRecord{
		ResourceType: "ai",
		ResourceID:   req.ToolCode,
		Action:       aiapp.AuditToolInvoke,
		UserID:       userID,
		Payload:      payload,
	})
}

type analyzeAlertRequest struct {
	AlertID        string `json:"alert_id" binding:"required"`
	TimeRange      string `json:"time_range"`
	IncludeLogs    bool   `json:"include_logs"`
	IncludeMetrics bool   `json:"include_metrics"`
	IncludeChanges bool   `json:"include_changes"`
}

// AnalyzeAlert POST /api/ai/analyze-alert（Alert §9.2）。
func (h *Handler) AnalyzeAlert(c *gin.Context) {
	if h.analyze == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "ai analyze service is not enabled")
		return
	}
	var req analyzeAlertRequest
	if err := httpx.BindJSON(c, &req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "alert_id is required")
		return
	}
	out, err := h.analyze.AnalyzeAlert(c.Request.Context(), c.GetString(middleware.CtxKeyUserID), aiapp.AnalyzeAlertInput{
		AlertID: req.AlertID, TimeRange: req.TimeRange,
		IncludeLogs: req.IncludeLogs, IncludeMetrics: req.IncludeMetrics, IncludeChanges: req.IncludeChanges,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}
