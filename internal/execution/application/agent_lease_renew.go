package application

import (
	"context"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 批次 J3：Agent 租约续租（契约 ops/execution-agent-contract.md §7.2）。
//
// 设计要点：
//   - 续期口径 now+TTL 自续租时刻起算（不在原 expires_at 累加，防提前续租膨胀生存期）；
//   - 原子条件续期由 LeaseRepository.RenewActive 收口，回收竞态不产生复活窗口；
//   - 最大生存期自 created_at 起算（leaseMaxLifetime，装配默认 24h），
//     防止心跳正常但命令卡死的 agent 无限持约挤占崩溃恢复语义；
//   - 续租不推进任务/步骤状态、不回写告警时间线，纯粹是租约簿记。

type RenewLeaseInput struct {
	LeaseID string
	StepID  string
}

type RenewLeaseResult struct {
	LeaseID         string `json:"lease_id"`
	ExpiresAt       int64  `json:"expires_at"`
	LeaseTTLSeconds int    `json:"lease_ttl_seconds"`
}

// RenewLease 续租：绑定校验（同日志/结果）→ 上限截断 → 原子条件续期 → 审计。
func (s *DispatchService) RenewLease(ctx context.Context, agent *domain.ExecutionAgent, taskID string, in RenewLeaseInput) (*RenewLeaseResult, error) {
	if s == nil || s.leases == nil || agent == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "dispatch service is not enabled")
	}
	lease, _, err := s.validateLease(ctx, agent, taskID, in.LeaseID, in.StepID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	lifetimeCap := lease.CreatedAt.Add(s.leaseMaxLifetime)
	newExpiresAt := now.Add(s.leaseTTL)
	if newExpiresAt.After(lifetimeCap) {
		// 部分续期：最后一次续期把 expires_at 截断到上限点。
		newExpiresAt = lifetimeCap
	}
	if !newExpiresAt.After(now) {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "execution lease max lifetime reached")
	}
	renewed, err := s.leases.RenewActive(ctx, lease.LeaseID, newExpiresAt, now)
	if err != nil {
		return nil, wrapExecError(err, "renew execution lease failed")
	}
	if !renewed {
		// 校验后被回收/过期：与 validateLease 同口径，agent 视为确定性租约丢失。
		return nil, apperr.New(apperr.CodeFailedPrecondition, "execution lease is not active")
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "execution", ResourceID: taskID, Action: AuditLeaseRenewed, UserID: "",
		Payload: map[string]any{
			"lease_id": lease.LeaseID, "step_id": in.StepID, "agent_id": agent.AgentID,
			"expires_at": newExpiresAt.Unix(),
		},
	})
	return &RenewLeaseResult{
		LeaseID: lease.LeaseID, ExpiresAt: newExpiresAt.Unix(), LeaseTTLSeconds: int(s.leaseTTL.Seconds()),
	}, nil
}
