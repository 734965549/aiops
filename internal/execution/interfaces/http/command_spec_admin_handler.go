package http

import (
	execapp "github.com/734965549/aiops/internal/execution/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
)

// 批次 L5b 受控脚本库管理面端点（ops/execution-agent-contract.md §3.2）。

type createCommandSpecRequest struct {
	CommandSpecID    string         `json:"command_spec_id"`
	Name             string         `json:"name" binding:"required"`
	ActionType       string         `json:"action_type"`
	MediumTypes      []string       `json:"medium_types" binding:"required"`
	RiskLevel        string         `json:"risk_level" binding:"required"`
	CommandTemplate  string         `json:"command_template" binding:"required"`
	ArgumentSchema   map[string]any `json:"argument_schema"`
	TimeoutSeconds   int            `json:"timeout_seconds" binding:"required"`
	AllowedExitCodes []int          `json:"allowed_exit_codes"`
	OutputRedaction  map[string]any `json:"output_redaction"`
	RequiredCaps     []string       `json:"required_caps"`
	Description      string         `json:"description"`
}

// CreateCommandSpec 创建规格（command_specs:create）。创建强制 enabled=false——
// 启用必须是独立的显式动作。
func (h *Handler) CreateCommandSpec(c *gin.Context) {
	if h.specs == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "command spec service is not enabled")
		return
	}
	var req createCommandSpecRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid create command spec request")
		return
	}
	out, err := h.specs.Create(c.Request.Context(), actorFromContext(c), execapp.CreateCommandSpecInput{
		CommandSpecID: req.CommandSpecID, Name: req.Name, ActionType: req.ActionType,
		MediumTypes: req.MediumTypes, RiskLevel: req.RiskLevel, CommandTemplate: req.CommandTemplate,
		ArgumentSchema: req.ArgumentSchema, TimeoutSeconds: req.TimeoutSeconds,
		AllowedExitCodes: req.AllowedExitCodes, OutputRedaction: req.OutputRedaction,
		RequiredCaps: req.RequiredCaps, Description: req.Description,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

type updateCommandSpecRequest struct {
	Name             *string        `json:"name"`
	ActionType       *string        `json:"action_type"`
	MediumTypes      *[]string      `json:"medium_types"`
	RiskLevel        *string        `json:"risk_level"`
	CommandTemplate  *string        `json:"command_template"`
	ArgumentSchema   map[string]any `json:"argument_schema"`
	TimeoutSeconds   *int           `json:"timeout_seconds"`
	AllowedExitCodes *[]int         `json:"allowed_exit_codes"`
	OutputRedaction  map[string]any `json:"output_redaction"`
	RequiredCaps     *[]string      `json:"required_caps"`
	Description      *string        `json:"description"`
}

// UpdateCommandSpec 部分更新（command_specs:update）；nil 字段不改动，
// enabled 不经此路径变更。
func (h *Handler) UpdateCommandSpec(c *gin.Context) {
	if h.specs == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "command spec service is not enabled")
		return
	}
	var req updateCommandSpecRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid update command spec request")
		return
	}
	out, err := h.specs.Update(c.Request.Context(), actorFromContext(c), c.Param("command_spec_id"), execapp.UpdateCommandSpecInput{
		Name: req.Name, ActionType: req.ActionType, MediumTypes: req.MediumTypes,
		RiskLevel: req.RiskLevel, CommandTemplate: req.CommandTemplate, ArgumentSchema: req.ArgumentSchema,
		TimeoutSeconds: req.TimeoutSeconds, AllowedExitCodes: req.AllowedExitCodes,
		OutputRedaction: req.OutputRedaction, RequiredCaps: req.RequiredCaps, Description: req.Description,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// EnableCommandSpec 启用规格（command_specs:update）。
func (h *Handler) EnableCommandSpec(c *gin.Context) { h.setCommandSpecEnabled(c, true) }

// DisableCommandSpec 禁用规格（command_specs:delete——disable 即删除语义）。
func (h *Handler) DisableCommandSpec(c *gin.Context) { h.setCommandSpecEnabled(c, false) }

func (h *Handler) setCommandSpecEnabled(c *gin.Context, enabled bool) {
	if h.specs == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "command spec service is not enabled")
		return
	}
	out, err := h.specs.SetEnabled(c.Request.Context(), actorFromContext(c), c.Param("command_spec_id"), enabled)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}
