package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// UpdateMediumInput 介体管理更新入参；零值字段不改动（部分更新语义）。
type UpdateMediumInput struct {
	Name              *string
	Description       *string
	Region            *string
	NetworkZone       *string
	Capabilities      *[]string
	AllowedCommandIDs *[]string
	MaxRiskLevel      *string
}

// Update 介体部分更新（批次 3.4c）。medium_type/environment 不可变（介体身份语义）；
// max_risk_level 只允许调低或持平？——不允许，管理面显式调整是合法运维动作，风险在审计留痕。
func (s *MediumService) Update(ctx context.Context, actor Actor, mediumID string, in UpdateMediumInput) (*MediumDTO, error) {
	if s == nil || s.media == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "medium service is not enabled")
	}
	m, err := s.media.GetByID(ctx, strings.TrimSpace(mediumID))
	if err != nil {
		return nil, wrapExecError(err, "get execution medium failed")
	}
	changed := map[string]any{}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return nil, apperr.New(apperr.CodeInvalidArgument, "name must not be empty")
		}
		if name != m.Name {
			changed["name"] = name
			m.Name = name
		}
	}
	if in.Description != nil {
		if v := strings.TrimSpace(*in.Description); v != m.Description {
			changed["description"] = true
			m.Description = v
		}
	}
	if in.Region != nil {
		if v := strings.TrimSpace(*in.Region); v != m.Region {
			changed["region"] = v
			m.Region = v
		}
	}
	if in.NetworkZone != nil {
		if v := strings.TrimSpace(*in.NetworkZone); v != m.NetworkZone {
			changed["network_zone"] = v
			m.NetworkZone = v
		}
	}
	if in.Capabilities != nil {
		m.Capabilities = cloneStringSlice(*in.Capabilities)
		changed["capabilities"] = m.Capabilities
	}
	if in.AllowedCommandIDs != nil {
		m.AllowedCommandIDs = cloneStringSlice(*in.AllowedCommandIDs)
		changed["allowed_command_ids"] = m.AllowedCommandIDs
	}
	if in.MaxRiskLevel != nil {
		risk := domain.RiskLevel(strings.ToLower(strings.TrimSpace(*in.MaxRiskLevel)))
		if !risk.IsValid() {
			return nil, apperr.New(apperr.CodeInvalidArgument, "invalid max_risk_level")
		}
		if risk != m.MaxRiskLevel {
			changed["max_risk_level"] = string(risk)
			m.MaxRiskLevel = risk
		}
	}
	if len(changed) == 0 {
		return toMediumDTO(*m), nil
	}
	m.UpdatedAt = s.now()
	if err := s.media.Update(ctx, m); err != nil {
		return nil, wrapExecError(err, "update execution medium failed")
	}
	s.recordAudit(ctx, actor.UserID, AuditMediumUpdate, m.MediumID, map[string]any{
		"medium_id": m.MediumID, "changed": changed,
	})
	return toMediumDTO(*m), nil
}

// SetEnabled 启停介体（批次 3.4c）。禁用时如有在线 agent 仅记录事实不阻断
// （介体禁用立即生效于 lease 匹配，agent 本身 lease 资格独立判定——语义登记契约）。
func (s *MediumService) SetEnabled(ctx context.Context, actor Actor, mediumID string, enabled bool) (*MediumDTO, error) {
	if s == nil || s.media == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "medium service is not enabled")
	}
	m, err := s.media.GetByID(ctx, strings.TrimSpace(mediumID))
	if err != nil {
		return nil, wrapExecError(err, "get execution medium failed")
	}
	if m.Enabled == enabled {
		return toMediumDTO(*m), nil
	}
	m.Enabled = enabled
	m.UpdatedAt = s.now()
	if err := s.media.Update(ctx, m); err != nil {
		return nil, wrapExecError(err, "toggle execution medium failed")
	}
	action := AuditMediumUpdate
	payload := map[string]any{"medium_id": m.MediumID, "enabled": enabled}
	if !enabled {
		action = AuditMediumDisable
	}
	s.recordAudit(ctx, actor.UserID, action, m.MediumID, payload)
	return toMediumDTO(*m), nil
}
