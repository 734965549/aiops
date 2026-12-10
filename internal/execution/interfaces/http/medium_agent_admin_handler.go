package http

import (
	execapp "github.com/734965549/aiops/internal/execution/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
)

// 批次 3.4c：Medium/Agent 用户侧管理端点。

type updateMediumRequest struct {
	Name              *string   `json:"name"`
	Description       *string   `json:"description"`
	Region            *string   `json:"region"`
	NetworkZone       *string   `json:"network_zone"`
	Capabilities      *[]string `json:"capabilities"`
	AllowedCommandIDs *[]string `json:"allowed_command_ids"`
	MaxRiskLevel      *string   `json:"max_risk_level"`
}

// UpdateMedium 介体部分更新（media:update）。
func (h *Handler) UpdateMedium(c *gin.Context) {
	if h.media == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "medium service is not enabled")
		return
	}
	var req updateMediumRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid update medium request")
		return
	}
	out, err := h.media.Update(c.Request.Context(), actorFromContext(c), c.Param("medium_id"), execapp.UpdateMediumInput{
		Name: req.Name, Description: req.Description, Region: req.Region, NetworkZone: req.NetworkZone,
		Capabilities: req.Capabilities, AllowedCommandIDs: req.AllowedCommandIDs, MaxRiskLevel: req.MaxRiskLevel,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// EnableMedium 启用介体（media:update）。
func (h *Handler) EnableMedium(c *gin.Context) { h.setMediumEnabled(c, true) }

// DisableMedium 禁用介体（media:update）；禁用立即生效于 lease 匹配。
func (h *Handler) DisableMedium(c *gin.Context) { h.setMediumEnabled(c, false) }

func (h *Handler) setMediumEnabled(c *gin.Context, enabled bool) {
	if h.media == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "medium service is not enabled")
		return
	}
	out, err := h.media.SetEnabled(c.Request.Context(), actorFromContext(c), c.Param("medium_id"), enabled)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

type agentListQuery struct {
	pagination.Query
	MediumID string `form:"medium_id"`
	Status   string `form:"status"`
}

// ListAgents 用户侧代理分页列表（agents:manage）。
func (h *Handler) ListAgents(c *gin.Context) {
	if h.agents == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "agent service is not enabled")
		return
	}
	var q agentListQuery
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	items, total, err := h.agents.List(c.Request.Context(), execapp.ListAgentsQuery{
		Page: q.Page, PageSize: q.PageSize, MediumID: q.MediumID, Status: q.Status, Keyword: q.Keyword,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, pagination.NewResult(items, total, q.Query))
}

// GetAgent 用户侧代理详情（agents:manage）。
func (h *Handler) GetAgent(c *gin.Context) {
	if h.agents == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "agent service is not enabled")
		return
	}
	out, err := h.agents.Get(c.Request.Context(), c.Param("agent_id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// DisableAgent 禁用代理（agents:manage）。
func (h *Handler) DisableAgent(c *gin.Context) { h.setAgentDisabled(c, true) }

// EnableAgent 启用代理（agents:manage）。
func (h *Handler) EnableAgent(c *gin.Context) { h.setAgentDisabled(c, false) }

func (h *Handler) setAgentDisabled(c *gin.Context, disabled bool) {
	if h.agents == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "agent service is not enabled")
		return
	}
	out, err := h.agents.SetDisabled(c.Request.Context(), actorFromContext(c), c.Param("agent_id"), disabled)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// ListAgentTokens 批次 10：token 清单（agents:manage；永不输出 hash/明文）。
func (h *Handler) ListAgentTokens(c *gin.Context) {
	if h.agents == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "agent service is not enabled")
		return
	}
	out, err := h.agents.ListAgentTokens(c.Request.Context(), c.Param("agent_id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

type revokeAgentTokenRequest struct {
	Reason string `json:"reason"`
}

// RevokeAgentToken 批次 10：显式吊销单个 token（入侵响应语义；幂等）。
func (h *Handler) RevokeAgentToken(c *gin.Context) {
	if h.agents == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "agent service is not enabled")
		return
	}
	var req revokeAgentTokenRequest
	if c.Request.Body != nil && c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid revoke request")
			return
		}
	}
	out, err := h.agents.RevokeAgentToken(c.Request.Context(),
		c.Param("agent_id"), c.Param("token_ref_id"), req.Reason, actorFromContext(c).UserID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}
