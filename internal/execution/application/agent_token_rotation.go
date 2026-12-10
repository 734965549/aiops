package application

import (
	"context"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/google/uuid"
)

// agent_token_rotation.go 批次 10：心跳内主动轮换。
//
// 语义钉扎（勿退化）：
//  1. 触发条件二选一：硬到期进入轮换窗口（<7d），或当前凭证已 superseded
//     （宽限内仍用旧凭证=上轮投递失败，必须重新铸币——明文只存哈希无法重发）。
//  2. 铸币节流：同 agent 存在 1h 内签发的其他 active token 时跳过，
//     病态不切换的 agent 最多每小时一次重投递尝试，72h 宽限用尽后锁定走人工重注册。
//  3. 每次铸币同步清理：除当前凭证与新币外，revoke 该 agent 其余 active token，
//     保持轮换链单线（审计语义 reason=rotation_cleanup）。
//  4. 旧凭证 superseded+72h 宽限，覆盖在途调用与 agent 持久化窗口。

// TokenRotationOutcome 轮换结果；RotatedToken 是明文，仅此一次出现在响应中。
type TokenRotationOutcome struct {
	RotatedToken   string
	TokenExpiresAt time.Time
}

// maybeRotateToken 评估并按需执行轮换；返回 nil 表示本轮未轮换。
// presented 是认证通过的凭证记录（非用户输入，由鉴权中间件链路传入）。
func (s *AgentService) maybeRotateToken(ctx context.Context, agentID string, presented *domain.AgentToken) (*TokenRotationOutcome, error) {
	if s.tokens == nil || presented == nil {
		return nil, nil
	}
	now := s.now()
	withinWindow := presented.ExpiresAt.Sub(now) <= AgentTokenRotationWindow
	superseded := presented.Status == domain.TokenStatusSuperseded
	if !withinWindow && !superseded {
		return nil, nil
	}

	existing, err := s.tokens.ListByAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	for i := range existing {
		other := &existing[i]
		if other.TokenRefID == presented.TokenRefID || other.Status != domain.TokenStatusActive {
			continue
		}
		// 铸币节流：1h 内已有未投递成功的后继——重发不可能（无明文），等下一窗口。
		if now.Sub(other.IssuedAt) < AgentTokenRemintThrottle {
			return nil, nil
		}
	}

	plaintext, err := s.register()
	if err != nil {
		return nil, err
	}
	newRef := "agtok-" + uuid.NewString()
	newRow := &domain.AgentToken{
		TokenRefID: newRef, AgentID: agentID, TokenHash: hashAgentToken(plaintext),
		Status: domain.TokenStatusActive, IssuedAt: now, ExpiresAt: now.Add(AgentTokenTTL),
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.tokens.Create(ctx, newRow); err != nil {
		return nil, err
	}

	// 当前凭证转入 superseded 宽限（已 superseded 的保持原宽限截止时间，不续期）。
	if presented.Status == domain.TokenStatusActive {
		graceEnd := now.Add(AgentTokenRotationGrace)
		presented.Status = domain.TokenStatusSuperseded
		presented.GraceExpiresAt = &graceEnd
	}
	presented.ReplacedBy = newRef
	presented.UpdatedAt = now
	if err := s.tokens.Update(ctx, presented); err != nil {
		return nil, err
	}

	// 轮换链单线化：吊销其余 active token（不含新币与当前凭证）。
	for i := range existing {
		other := &existing[i]
		if other.TokenRefID == presented.TokenRefID || other.Status != domain.TokenStatusActive {
			continue
		}
		other.Status = domain.TokenStatusRevoked
		other.RevokedAt = &now
		other.RevokeReason = "rotation_cleanup"
		other.UpdatedAt = now
		_ = s.tokens.Update(ctx, other)
	}

	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "execution_agent", ResourceID: agentID, Action: AuditAgentTokenRotate, UserID: "",
		Payload: map[string]any{
			"agent_id": agentID, "old_token_ref": presented.TokenRefID, "new_token_ref": newRef,
			"expires_at": newRow.ExpiresAt.Unix(),
		},
	})
	return &TokenRotationOutcome{RotatedToken: plaintext, TokenExpiresAt: newRow.ExpiresAt}, nil
}
