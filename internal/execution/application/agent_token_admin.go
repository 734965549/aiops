package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// agent_token_admin.go 批次 10：token 清单管理面（运维员语义，非 agent 链路）。

// AgentTokenDTO token 清单视图——永不输出 hash 或明文。
type AgentTokenDTO struct {
	TokenRefID     string `json:"token_ref_id"`
	AgentID        string `json:"agent_id"`
	Status         string `json:"status"`
	IssuedAt       int64  `json:"issued_at"`
	ExpiresAt      int64  `json:"expires_at"`
	GraceExpiresAt int64  `json:"grace_expires_at,omitempty"`
	ReplacedBy     string `json:"replaced_by,omitempty"`
	RevokedAt      int64  `json:"revoked_at,omitempty"`
	RevokeReason   string `json:"revoke_reason,omitempty"`
}

func toAgentTokenDTO(t *domain.AgentToken) *AgentTokenDTO {
	dto := &AgentTokenDTO{
		TokenRefID: t.TokenRefID, AgentID: t.AgentID, Status: string(t.Status),
		IssuedAt: t.IssuedAt.Unix(), ExpiresAt: t.ExpiresAt.Unix(),
		ReplacedBy: t.ReplacedBy, RevokeReason: t.RevokeReason,
	}
	if t.GraceExpiresAt != nil {
		dto.GraceExpiresAt = t.GraceExpiresAt.Unix()
	}
	if t.RevokedAt != nil {
		dto.RevokedAt = t.RevokedAt.Unix()
	}
	return dto
}

// ListAgentTokens 列出 agent 的 token 清单（按签发时间倒序）。
func (s *AgentService) ListAgentTokens(ctx context.Context, agentID string) ([]*AgentTokenDTO, error) {
	if s == nil || s.tokens == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "agent service is not enabled")
	}
	rows, err := s.tokens.ListByAgent(ctx, strings.TrimSpace(agentID))
	if err != nil {
		return nil, wrapExecError(err, "list agent tokens failed")
	}
	out := make([]*AgentTokenDTO, 0, len(rows))
	for i := range rows {
		out = append(out, toAgentTokenDTO(&rows[i]))
	}
	return out, nil
}

// RevokeAgentTokenResult 吊销结果；remaining_active 供运维判断锁定风险。
type RevokeAgentTokenResult struct {
	TokenRefID      string `json:"token_ref_id"`
	Status          string `json:"status"`
	RemainingActive int    `json:"remaining_active"`
}

// RevokeAgentToken 显式吊销单个 token（入侵响应/运维纠错语义）。
// 幂等：重复吊销已吊销 token 返回成功结果而非错误——运维重试安全。
func (s *AgentService) RevokeAgentToken(ctx context.Context, agentID, tokenRefID, reason, userID string) (*RevokeAgentTokenResult, error) {
	if s == nil || s.tokens == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "agent service is not enabled")
	}
	agentID = strings.TrimSpace(agentID)
	tokenRefID = strings.TrimSpace(tokenRefID)
	rows, err := s.tokens.ListByAgent(ctx, agentID)
	if err != nil {
		return nil, wrapExecError(err, "list agent tokens failed")
	}
	var target *domain.AgentToken
	remaining := 0
	for i := range rows {
		if rows[i].TokenRefID == tokenRefID {
			target = &rows[i]
		} else if rows[i].Status == domain.TokenStatusActive {
			remaining++
		}
	}
	if target == nil {
		return nil, apperr.New(apperr.CodeNotFound, "agent token not found")
	}
	if target.Status != domain.TokenStatusRevoked {
		now := s.now()
		target.Status = domain.TokenStatusRevoked
		target.RevokedAt = &now
		target.RevokeReason = strings.TrimSpace(reason)
		if target.RevokeReason == "" {
			target.RevokeReason = "manual_revoke"
		}
		target.UpdatedAt = now
		if err := s.tokens.Update(ctx, target); err != nil {
			return nil, wrapExecError(err, "revoke agent token failed")
		}
		_ = s.audit.Record(ctx, AuditRecord{
			ResourceType: "execution_agent", ResourceID: agentID, Action: AuditAgentTokenRevoke, UserID: userID,
			Payload: map[string]any{
				"agent_id": agentID, "token_ref_id": tokenRefID, "reason": target.RevokeReason,
				"remaining_active": remaining,
			},
		})
	}
	return &RevokeAgentTokenResult{
		TokenRefID: tokenRefID, Status: string(domain.TokenStatusRevoked), RemainingActive: remaining,
	}, nil
}
