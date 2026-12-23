// Package http 是 Asset 上下文的 HTTP 适配层。
package http

import (
	"strconv"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/734965549/aiops/pkg/transport/http/middleware"

	"github.com/gin-gonic/gin"
)

// Handler 资产管理 HTTP 层。
type Handler struct {
	assets                *assetapp.AssetService
	matchRules            *assetapp.MatchRuleService
	sync                  *assetapp.SyncService
	topology              *assetapp.TopologyService
	dependencies          *assetapp.DependencyCandidateService
	serviceIdentities     *assetapp.ServiceIdentityCandidateService
	identityAutomation    *assetapp.ServiceIdentityAutomationService
	dbAccountAttributions *assetapp.DBAccountAttributionService
	dbDirectCredentials   *assetapp.DBDirectCredentialService
	topologyWeave         *assetapp.TopologyWeaveService
	topologyWeaveSettings *assetapp.TopologyWeaveSettingsService
}

// NewHandler 构造 Handler。
func NewHandler(assets *assetapp.AssetService, matchRules *assetapp.MatchRuleService, sync *assetapp.SyncService, topology *assetapp.TopologyService, dependencies ...*assetapp.DependencyCandidateService) *Handler {
	h := &Handler{assets: assets, matchRules: matchRules, sync: sync, topology: topology}
	if len(dependencies) > 0 {
		h.dependencies = dependencies[0]
	}
	return h
}

// SetServiceIdentityCandidateService 装配服务身份候选用例；未装配时对应端点 fail-closed 为 UNAVAILABLE。
func (h *Handler) SetServiceIdentityCandidateService(service *assetapp.ServiceIdentityCandidateService) {
	if h != nil {
		h.serviceIdentities = service
	}
}

// SetServiceIdentityAutomationService 装配 Slice 5 AI 自动判定服务；未装配时对应端点 fail-closed。
func (h *Handler) SetServiceIdentityAutomationService(service *assetapp.ServiceIdentityAutomationService) {
	if h != nil {
		h.identityAutomation = service
	}
}

// SetTopologyWeaveService 装配拓扑编织服务（adr-huawei-native-first-sync W3）；
// 未装配时对应端点 fail-closed 为 UNAVAILABLE。
func (h *Handler) SetTopologyWeaveService(service *assetapp.TopologyWeaveService) {
	if h != nil {
		h.topologyWeave = service
	}
}

// SetTopologyWeaveSettingsService 装配运行时织网开关服务；未装配时对应端点 fail-closed。
func (h *Handler) SetTopologyWeaveSettingsService(service *assetapp.TopologyWeaveSettingsService) {
	if h != nil {
		h.topologyWeaveSettings = service
	}
}

type createApplicationRequest struct {
	ID                        string   `json:"id"`
	Name                      string   `json:"name" binding:"required"`
	Environment               string   `json:"environment"`
	Namespace                 string   `json:"namespace"`
	BusinessLine              string   `json:"business_line"`
	Cluster                   string   `json:"cluster"`
	Description               string   `json:"description"`
	ObservabilityServiceNames []string `json:"observability_service_names"`
}

type createResourceRequest struct {
	ID            string `json:"id"`
	ApplicationID string `json:"application_id" binding:"required"`
	Name          string `json:"name"`
	ResourceType  string `json:"resource_type"`
	Namespace     string `json:"namespace"`
	Pod           string `json:"pod"`
	Node          string `json:"node"`
	Instance      string `json:"instance"`
}

type updateApplicationRequest struct {
	Name                      string   `json:"name" binding:"required"`
	Environment               string   `json:"environment"`
	Namespace                 string   `json:"namespace"`
	BusinessLine              string   `json:"business_line"`
	Cluster                   string   `json:"cluster"`
	Description               string   `json:"description"`
	ObservabilityServiceNames []string `json:"observability_service_names"`
}

type updateResourceRequest struct {
	Name         string `json:"name"`
	ResourceType string `json:"resource_type"`
	Namespace    string `json:"namespace"`
	Pod          string `json:"pod"`
	Node         string `json:"node"`
	Instance     string `json:"instance"`
}

// ListApplications GET /api/assets/applications
func (h *Handler) ListApplications(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	var q struct {
		pagination.Query
		BusinessLine string `form:"business_line"`
		Environment  string `form:"environment"`
		Cluster      string `form:"cluster"`
	}
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	items, total, err := h.assets.ListApplications(c.Request.Context(), assetapp.ListApplicationsQuery{
		Page: q.Page, PageSize: q.PageSize,
		BusinessLine: q.BusinessLine, Environment: q.Environment, Cluster: q.Cluster,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, pagination.NewResult(items, total, q.Query))
}

// DimensionOptions GET /api/assets/dimension-options（adr-global-context-switcher 决策 1.1）
// 顶栏全局切换器字典：从已登记应用 distinct 派生 business_line/environment/cluster 候选值。
func (h *Handler) DimensionOptions(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	out, err := h.assets.DimensionOptions(c.Request.Context())
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// GetApplication GET /api/assets/applications/:application_id
func (h *Handler) GetApplication(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	out, err := h.assets.GetApplication(c.Request.Context(), c.Param("application_id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// CreateApplication POST /api/assets/applications
func (h *Handler) CreateApplication(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	var req createApplicationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "name is required")
		return
	}
	out, err := h.assets.CreateApplication(c.Request.Context(), actorFromContext(c), assetapp.CreateApplicationInput{
		ID: req.ID, Name: req.Name, Environment: req.Environment,
		Namespace: req.Namespace, BusinessLine: req.BusinessLine, Cluster: req.Cluster,
		Description:               req.Description,
		ObservabilityServiceNames: req.ObservabilityServiceNames,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// UpdateApplication PUT /api/assets/applications/:id
func (h *Handler) UpdateApplication(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	var req updateApplicationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "name is required")
		return
	}
	out, err := h.assets.UpdateApplication(c.Request.Context(), c.Param("id"), actorFromContext(c), assetapp.UpdateApplicationInput{
		Name: req.Name, Environment: req.Environment,
		Namespace: req.Namespace, BusinessLine: req.BusinessLine, Cluster: req.Cluster,
		Description:               req.Description,
		ObservabilityServiceNames: req.ObservabilityServiceNames,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// DeleteApplication DELETE /api/assets/applications/:id
func (h *Handler) DeleteApplication(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	if err := h.assets.DeleteApplication(c.Request.Context(), c.Param("id"), actorFromContext(c)); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"deleted": true})
}

// ListResources GET /api/assets/applications/:application_id/resources
func (h *Handler) ListResources(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	var q pagination.Query
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	items, total, err := h.assets.ListResources(c.Request.Context(), c.Param("application_id"), assetapp.ListResourcesQuery{
		Page:              q.Page,
		PageSize:          q.PageSize,
		CloudResourceType: c.Query("cloud_resource_type"),
		Region:            c.Query("region"),
		SyncStatus:        c.Query("sync_status"),
		Keyword:           c.Query("keyword"),
		Source:            c.Query("source"),
		SortBy:            c.Query("sort_by"),
		SortOrder:         c.Query("sort_order"),
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, pagination.NewResult(items, total, q))
}

// ListResourceFilterOptions GET /api/assets/applications/:application_id/resource-facets
func (h *Handler) ListResourceFilterOptions(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	out, err := h.assets.ListResourceFilterOptions(c.Request.Context(), c.Param("application_id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// GetResource GET /api/assets/resources/:id
func (h *Handler) GetResource(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	out, err := h.assets.GetResource(c.Request.Context(), c.Param("id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// CreateResource POST /api/assets/resources
func (h *Handler) CreateResource(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	var req createResourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "application_id is required")
		return
	}
	out, err := h.assets.CreateResource(c.Request.Context(), actorFromContext(c), assetapp.CreateResourceInput{
		ID: req.ID, ApplicationID: req.ApplicationID, Name: req.Name,
		ResourceType: req.ResourceType, Namespace: req.Namespace,
		Pod: req.Pod, Node: req.Node, Instance: req.Instance,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// UpdateResource PUT /api/assets/resources/:id
func (h *Handler) UpdateResource(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	var req updateResourceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	out, err := h.assets.UpdateResource(c.Request.Context(), c.Param("id"), actorFromContext(c), assetapp.UpdateResourceInput{
		Name: req.Name, ResourceType: req.ResourceType, Namespace: req.Namespace,
		Pod: req.Pod, Node: req.Node, Instance: req.Instance,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// DeleteResource DELETE /api/assets/resources/:id
func (h *Handler) DeleteResource(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	if err := h.assets.DeleteResource(c.Request.Context(), c.Param("id"), actorFromContext(c)); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"deleted": true})
}

type triggerSyncRequest struct {
	AccountID string `json:"account_id" binding:"required"`
}

// TriggerSync POST /api/assets/sync
func (h *Handler) TriggerSync(c *gin.Context) {
	if h.sync == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset sync service is not enabled")
		return
	}
	var req triggerSyncRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "account_id is required")
		return
	}
	out, err := h.sync.TriggerSync(c.Request.Context(), actorFromContext(c), assetapp.TriggerSyncInput{
		AccountID: req.AccountID,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// ListSyncBatches GET /api/assets/sync/batches
func (h *Handler) ListSyncBatches(c *gin.Context) {
	if h.sync == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset sync service is not enabled")
		return
	}
	var q struct {
		pagination.Query
		AccountID string `form:"account_id"`
	}
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	items, total, err := h.sync.ListBatches(c.Request.Context(), actorFromContext(c), assetapp.ListSyncBatchesQuery{
		Page:                 q.Page,
		PageSize:             q.PageSize,
		IntegrationAccountID: q.AccountID,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, pagination.NewResult(items, total, q.Query))
}

// GetSyncBatch GET /api/assets/sync/batches/:batch_id
func (h *Handler) GetSyncBatch(c *gin.Context) {
	if h.sync == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset sync service is not enabled")
		return
	}
	out, err := h.sync.GetBatch(c.Request.Context(), actorFromContext(c), c.Param("batch_id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

type createMatchRuleRequest struct {
	ID                string `json:"id"`
	Name              string `json:"name" binding:"required"`
	Enabled           *bool  `json:"enabled"`
	Priority          int    `json:"priority"`
	TargetType        string `json:"target_type"`
	SourceType        string `json:"source_type"`
	LabelKey          string `json:"label_key" binding:"required"`
	LabelValuePattern string `json:"label_value_pattern" binding:"required"`
	ApplicationID     string `json:"application_id" binding:"required"`
	ResourceID        string `json:"resource_id"`
}

type updateMatchRuleRequest struct {
	Name              string `json:"name" binding:"required"`
	Enabled           *bool  `json:"enabled"`
	Priority          int    `json:"priority"`
	TargetType        string `json:"target_type"`
	SourceType        string `json:"source_type"`
	LabelKey          string `json:"label_key" binding:"required"`
	LabelValuePattern string `json:"label_value_pattern" binding:"required"`
	ApplicationID     string `json:"application_id" binding:"required"`
	ResourceID        string `json:"resource_id"`
}

// ListMatchRules GET /api/assets/match-rules
func (h *Handler) ListMatchRules(c *gin.Context) {
	if h.matchRules == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "match rule service is not enabled")
		return
	}
	var q pagination.Query
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	items, total, err := h.matchRules.List(c.Request.Context(), assetapp.ListMatchRulesQuery{
		Page: q.Page, PageSize: q.PageSize,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, pagination.NewResult(items, total, q))
}

// CreateMatchRule POST /api/assets/match-rules
func (h *Handler) CreateMatchRule(c *gin.Context) {
	if h.matchRules == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "match rule service is not enabled")
		return
	}
	var req createMatchRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid match rule request")
		return
	}
	out, err := h.matchRules.Create(c.Request.Context(), actorFromContext(c), assetapp.CreateMatchRuleInput{
		ID: req.ID, Name: req.Name, Enabled: req.Enabled, Priority: req.Priority,
		TargetType: req.TargetType, SourceType: req.SourceType,
		LabelKey: req.LabelKey, LabelValuePattern: req.LabelValuePattern,
		ApplicationID: req.ApplicationID, ResourceID: req.ResourceID,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// UpdateMatchRule PUT /api/assets/match-rules/:id
func (h *Handler) UpdateMatchRule(c *gin.Context) {
	if h.matchRules == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "match rule service is not enabled")
		return
	}
	var req updateMatchRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid match rule request")
		return
	}
	out, err := h.matchRules.Update(c.Request.Context(), c.Param("id"), actorFromContext(c), assetapp.UpdateMatchRuleInput{
		Name: req.Name, Enabled: req.Enabled, Priority: req.Priority,
		TargetType: req.TargetType, SourceType: req.SourceType,
		LabelKey: req.LabelKey, LabelValuePattern: req.LabelValuePattern,
		ApplicationID: req.ApplicationID, ResourceID: req.ResourceID,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// DeleteMatchRule DELETE /api/assets/match-rules/:id
func (h *Handler) DeleteMatchRule(c *gin.Context) {
	if h.matchRules == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "match rule service is not enabled")
		return
	}
	if err := h.matchRules.Delete(c.Request.Context(), c.Param("id"), actorFromContext(c)); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"deleted": true})
}

// GetResourceMetrics GET /api/assets/resources/:id/metrics?window=1h|6h|24h（批次 W7b）
func (h *Handler) GetResourceMetrics(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	out, err := h.assets.QueryResourceMetrics(c.Request.Context(), c.GetString(middleware.CtxKeyUserID), c.Param("id"), c.Query("window"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// GetResourceLogs GET /api/assets/resources/:id/logs?window=1h|6h|24h&keyword=&limit=（批次 W7d）
func (h *Handler) GetResourceLogs(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	limit := 0
	if raw := c.Query("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}
	out, err := h.assets.QueryResourceLogs(c.Request.Context(), c.GetString(middleware.CtxKeyUserID), c.Param("id"), c.Query("window"), c.Query("keyword"), limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// GetApplicationMetrics GET /api/assets/applications/:application_id/metrics?window=1h|6h|24h（批次 K6）
func (h *Handler) GetApplicationMetrics(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	out, err := h.assets.QueryApplicationMetrics(c.Request.Context(), c.GetString(middleware.CtxKeyUserID), c.Param("application_id"), c.Query("window"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// GetApplicationLogs GET /api/assets/applications/:application_id/logs?window=1h|6h|24h&keyword=&limit=（批次 K6）
func (h *Handler) GetApplicationLogs(c *gin.Context) {
	if h.assets == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "asset service is not enabled")
		return
	}
	limit := 0
	if raw := c.Query("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}
	out, err := h.assets.QueryApplicationLogs(c.Request.Context(), c.GetString(middleware.CtxKeyUserID), c.Param("application_id"), c.Query("window"), c.Query("keyword"), limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}
