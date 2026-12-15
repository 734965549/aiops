package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 批次 L5b 受控脚本库管理面（ops/execution-agent-contract.md §3.2）。
// 安全不变量：本 CRUD 只改变"谁可以定义受控模板"（迁移作者 -> 持权限管理员），
// AI/前端仍不能提交自由 shell 串——模板静态文本、占位符闭集、参数值闸门与运行期完全一致。
// 快照语义：规格更新/禁用不回溯已物化任务（步骤已快照模板与参数），只影响新任务。

// CreateCommandSpecInput 创建入参。Enabled 字段刻意不存在——
// 创建强制 enabled=false，启用必须是独立的显式动作（契约 §3.2）。
type CreateCommandSpecInput struct {
	CommandSpecID    string
	Name             string
	ActionType       string
	MediumTypes      []string
	RiskLevel        string
	CommandTemplate  string
	ArgumentSchema   map[string]any
	TimeoutSeconds   int
	AllowedExitCodes []int
	OutputRedaction  map[string]any
	RequiredCaps     []string
	Description      string
}

// UpdateCommandSpecInput 部分更新入参；nil 字段不改动。
// CommandSpecID 不可变；Enabled 不经此路径变更（enable/disable 独立端点）。
type UpdateCommandSpecInput struct {
	Name             *string
	ActionType       *string
	MediumTypes      *[]string
	RiskLevel        *string
	CommandTemplate  *string
	ArgumentSchema   map[string]any
	TimeoutSeconds   *int
	AllowedExitCodes *[]int
	OutputRedaction  map[string]any
	RequiredCaps     *[]string
	Description      *string
}

// Create 创建受控命令规格（command_specs:create）。强制 enabled=false。
func (s *CommandSpecService) Create(ctx context.Context, actor Actor, in CreateCommandSpecInput) (*CommandSpecDTO, error) {
	if s == nil || s.specs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "command spec service is not enabled")
	}
	spec, err := buildNewCommandSpec(in, s.now())
	if err != nil {
		return nil, err
	}
	if err := s.specs.Create(ctx, spec); err != nil {
		return nil, wrapExecError(err, "create command spec failed")
	}
	s.recordAudit(ctx, actor.UserID, AuditCommandSpecCreate, spec.CommandSpecID, map[string]any{
		"command_spec_id":  spec.CommandSpecID,
		"name":             spec.Name,
		"risk_level":       string(spec.RiskLevel),
		"medium_types":     spec.MediumTypes,
		"command_template": spec.CommandTemplate,
	})
	return toCommandSpecDTO(*spec), nil
}

func buildNewCommandSpec(in CreateCommandSpecInput, now time.Time) (*domain.CommandSpec, error) {
	id := strings.TrimSpace(in.CommandSpecID)
	if id == "" {
		id = generateCommandSpecID()
	} else if !validateCommandSpecIDFormat(id) {
		return nil, apperr.New(apperr.CodeInvalidArgument, "command_spec_id must match ^[a-z][a-z0-9_]{2,63}$")
	}
	risk, err := validateSpecRiskLevel(in.RiskLevel)
	if err != nil {
		return nil, err
	}
	actionType, err := validateSpecActionType(in.ActionType)
	if err != nil {
		return nil, err
	}
	mediumTypes, err := validateSpecMediumTypes(in.MediumTypes)
	if err != nil {
		return nil, err
	}
	if err := validateSpecCoreFields(in.Name, in.CommandTemplate, in.TimeoutSeconds, in.AllowedExitCodes, in.RequiredCaps); err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(in.Description)) > 512 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "description must be at most 512 characters")
	}
	schema := cloneSchemaMap(in.ArgumentSchema)
	if err := validateArgumentSchemaShape(schema); err != nil {
		return nil, err
	}
	if err := validateTemplateClosure(strings.TrimSpace(in.CommandTemplate), schema); err != nil {
		return nil, err
	}
	if err := validateRedactionPatterns(in.OutputRedaction); err != nil {
		return nil, err
	}
	return &domain.CommandSpec{
		CommandSpecID: id, Name: strings.TrimSpace(in.Name), ActionType: actionType,
		MediumTypes: mediumTypes, RiskLevel: risk,
		CommandTemplate: strings.TrimSpace(in.CommandTemplate), ArgumentSchema: schema,
		TimeoutSeconds: in.TimeoutSeconds, AllowedExitCodes: cloneIntSlice(in.AllowedExitCodes),
		OutputRedaction: cloneSchemaMap(in.OutputRedaction), RequiredCaps: cloneStringSlice(in.RequiredCaps),
		Enabled: false, Description: strings.TrimSpace(in.Description),
		CreatedAt: now, UpdatedAt: now,
	}, nil
}

// Update 部分更新（command_specs:update）。模板与 schema 联动校验：
// 任一单边更新时，以更新后的组合重跑闭集校验（否则单边更新可制造运行期必然失败的组合）。
func (s *CommandSpecService) Update(ctx context.Context, actor Actor, commandSpecID string, in UpdateCommandSpecInput) (*CommandSpecDTO, error) {
	if s == nil || s.specs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "command spec service is not enabled")
	}
	spec, err := s.specs.GetByID(ctx, strings.TrimSpace(commandSpecID))
	if err != nil {
		return nil, wrapExecError(err, "get command spec failed")
	}
	changed := map[string]any{}
	if err := applyCommandSpecUpdate(spec, in, changed); err != nil {
		return nil, err
	}
	if len(changed) == 0 {
		return toCommandSpecDTO(*spec), nil
	}
	// 联动闭集校验：以最终生效组合重跑（模板/参数 schema/脱敏任一变化都重验）。
	if err := validateTemplateClosure(spec.CommandTemplate, spec.ArgumentSchema); err != nil {
		return nil, err
	}
	if err := validateArgumentSchemaShape(spec.ArgumentSchema); err != nil {
		return nil, err
	}
	if err := validateRedactionPatterns(spec.OutputRedaction); err != nil {
		return nil, err
	}
	spec.UpdatedAt = s.now()
	if err := s.specs.Update(ctx, spec); err != nil {
		return nil, wrapExecError(err, "update command spec failed")
	}
	s.recordAudit(ctx, actor.UserID, AuditCommandSpecUpdate, spec.CommandSpecID, map[string]any{
		"command_spec_id": spec.CommandSpecID, "changed": changed,
	})
	return toCommandSpecDTO(*spec), nil
}

func applyCommandSpecUpdate(spec *domain.CommandSpec, in UpdateCommandSpecInput, changed map[string]any) error {
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || len(name) > 128 {
			return apperr.New(apperr.CodeInvalidArgument, "name must be non-empty and at most 128 characters")
		}
		if name != spec.Name {
			changed["name"] = name
			spec.Name = name
		}
	}
	if in.Description != nil {
		v := strings.TrimSpace(*in.Description)
		if len(v) > 512 {
			return apperr.New(apperr.CodeInvalidArgument, "description must be at most 512 characters")
		}
		if v != spec.Description {
			changed["description"] = true
			spec.Description = v
		}
	}
	if in.ActionType != nil {
		actionType, err := validateSpecActionType(*in.ActionType)
		if err != nil {
			return err
		}
		if actionType != spec.ActionType {
			changed["action_type"] = actionType
			spec.ActionType = actionType
		}
	}
	if in.MediumTypes != nil {
		mediumTypes, err := validateSpecMediumTypes(*in.MediumTypes)
		if err != nil {
			return err
		}
		changed["medium_types"] = mediumTypes
		spec.MediumTypes = mediumTypes
	}
	if in.RiskLevel != nil {
		risk, err := validateSpecRiskLevel(*in.RiskLevel)
		if err != nil {
			return err
		}
		if risk != spec.RiskLevel {
			changed["risk_level"] = string(risk)
			spec.RiskLevel = risk
		}
	}
	if in.CommandTemplate != nil {
		tpl := strings.TrimSpace(*in.CommandTemplate)
		if len(tpl) < 1 || len(tpl) > 4096 {
			return apperr.New(apperr.CodeInvalidArgument, "command_template must be non-empty and at most 4096 characters")
		}
		if tpl != spec.CommandTemplate {
			changed["command_template"] = tpl
			spec.CommandTemplate = tpl
		}
	}
	if in.ArgumentSchema != nil {
		schema := cloneSchemaMap(in.ArgumentSchema)
		changed["argument_schema"] = true
		spec.ArgumentSchema = schema
	}
	if in.TimeoutSeconds != nil {
		if *in.TimeoutSeconds < 1 || *in.TimeoutSeconds > 86400 {
			return apperr.New(apperr.CodeInvalidArgument, "timeout_seconds must be between 1 and 86400")
		}
		if *in.TimeoutSeconds != spec.TimeoutSeconds {
			changed["timeout_seconds"] = *in.TimeoutSeconds
			spec.TimeoutSeconds = *in.TimeoutSeconds
		}
	}
	if in.AllowedExitCodes != nil {
		for _, code := range *in.AllowedExitCodes {
			if code < 0 || code > 255 {
				return apperr.New(apperr.CodeInvalidArgument, "allowed_exit_codes elements must be integers between 0 and 255")
			}
		}
		changed["allowed_exit_codes"] = cloneIntSlice(*in.AllowedExitCodes)
		spec.AllowedExitCodes = cloneIntSlice(*in.AllowedExitCodes)
	}
	if in.OutputRedaction != nil {
		changed["output_redaction"] = true
		spec.OutputRedaction = cloneSchemaMap(in.OutputRedaction)
	}
	if in.RequiredCaps != nil {
		for _, cap := range *in.RequiredCaps {
			v := strings.TrimSpace(cap)
			if v == "" || len(v) > 64 {
				return apperr.New(apperr.CodeInvalidArgument, "required_caps elements must be non-empty strings of at most 64 characters")
			}
		}
		changed["required_caps"] = cloneStringSlice(*in.RequiredCaps)
		spec.RequiredCaps = cloneStringSlice(*in.RequiredCaps)
	}
	return nil
}

// SetEnabled 启停规格（enable: update 权限；disable: delete 权限——
// disable 即删除语义，权限映射与 migration 0022 种子描述一致）。
// 禁用立即生效于新任务创建与 Runbook 展开（loadEnabledCommandSpec fail-closed）；
// 进行中/已物化任务不受影响（快照语义，登记契约）。
func (s *CommandSpecService) SetEnabled(ctx context.Context, actor Actor, commandSpecID string, enabled bool) (*CommandSpecDTO, error) {
	if s == nil || s.specs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "command spec service is not enabled")
	}
	spec, err := s.specs.GetByID(ctx, strings.TrimSpace(commandSpecID))
	if err != nil {
		return nil, wrapExecError(err, "get command spec failed")
	}
	if spec.Enabled == enabled {
		return toCommandSpecDTO(*spec), nil
	}
	spec.Enabled = enabled
	spec.UpdatedAt = s.now()
	if err := s.specs.Update(ctx, spec); err != nil {
		return nil, wrapExecError(err, "toggle command spec failed")
	}
	action := AuditCommandSpecEnable
	if !enabled {
		action = AuditCommandSpecDisable
	}
	s.recordAudit(ctx, actor.UserID, action, spec.CommandSpecID, map[string]any{
		"command_spec_id": spec.CommandSpecID, "enabled": enabled,
	})
	return toCommandSpecDTO(*spec), nil
}

func (s *CommandSpecService) recordAudit(ctx context.Context, userID string, action AuditAction, resourceID string, payload map[string]any) {
	if s == nil || s.audit == nil {
		return
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "execution_command_spec", ResourceID: resourceID, Action: action, UserID: userID, Payload: payload,
	})
}

// generateCommandSpecID 服务端生成规格 ID（cmd_<8位hex>，符合 ^[a-z][a-z0-9_]{2,63}$）。
func generateCommandSpecID() string {
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		return "cmd_" + hex.EncodeToString([]byte(strings.ReplaceAll(time.Now().Format("150405"), ".", "")))[:8]
	}
	return "cmd_" + hex.EncodeToString(buf)
}

func cloneSchemaMap(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneIntSlice(in []int) []int {
	if len(in) == 0 {
		return []int{}
	}
	out := make([]int, len(in))
	copy(out, in)
	return out
}
