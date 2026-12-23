package http

import (
	assetapp "github.com/734965549/aiops/internal/asset/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
)

// 运行时织网开关 HTTP 端点（2026-12-22）。
// GET 返回生效开关与部署配置层信息；PUT 局部更新并写审计（app:assets:write）。

type weaveSettingsDTO struct {
	WeaveEnabled             bool    `json:"weave_enabled"`
	LifecycleEnabled         bool    `json:"lifecycle_enabled"`
	ConfigWeaveEnabled       bool    `json:"config_weave_enabled"`
	ConfigLifecycleEnabled   bool    `json:"config_lifecycle_enabled"`
	WeaveIntervalSeconds     int     `json:"weave_interval_seconds"`
	LifecycleIntervalSeconds int     `json:"lifecycle_interval_seconds"`
	UpdatedBy                string  `json:"updated_by"`
	UpdatedAt                *string `json:"updated_at,omitempty"`
}

func toWeaveSettingsDTO(view *assetapp.TopologyWeaveSettingsView) weaveSettingsDTO {
	dto := weaveSettingsDTO{
		WeaveEnabled:             view.WeaveEnabled,
		LifecycleEnabled:         view.LifecycleEnabled,
		ConfigWeaveEnabled:       view.ConfigWeaveEnabled,
		ConfigLifecycleEnabled:   view.ConfigLifecycleEnabled,
		WeaveIntervalSeconds:     view.WeaveIntervalSeconds,
		LifecycleIntervalSeconds: view.LifecycleIntervalSeconds,
		UpdatedBy:                view.UpdatedBy,
	}
	if view.UpdatedAt != nil {
		updated := view.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z")
		dto.UpdatedAt = &updated
	}
	return dto
}

func (h *Handler) weaveSettingsService() *assetapp.TopologyWeaveSettingsService {
	if h == nil {
		return nil
	}
	return h.topologyWeaveSettings
}

// GetTopologyWeaveSettings GET /api/assets/topology/weave-settings
func (h *Handler) GetTopologyWeaveSettings(c *gin.Context) {
	svc := h.weaveSettingsService()
	if svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "topology weave settings is not enabled")
		return
	}
	view, err := svc.Get(c.Request.Context())
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, toWeaveSettingsDTO(view))
}

type updateTopologyWeaveSettingsRequest struct {
	WeaveEnabled     *bool `json:"weave_enabled"`
	LifecycleEnabled *bool `json:"lifecycle_enabled"`
}

// UpdateTopologyWeaveSettings PUT /api/assets/topology/weave-settings
func (h *Handler) UpdateTopologyWeaveSettings(c *gin.Context) {
	svc := h.weaveSettingsService()
	if svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "topology weave settings is not enabled")
		return
	}
	var req updateTopologyWeaveSettingsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid request body")
		return
	}
	view, err := svc.Update(c.Request.Context(), actorFromContext(c), assetapp.TopologyWeaveSettingsInput{
		WeaveEnabled:     req.WeaveEnabled,
		LifecycleEnabled: req.LifecycleEnabled,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, toWeaveSettingsDTO(view))
}
