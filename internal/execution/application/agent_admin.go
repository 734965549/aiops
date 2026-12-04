package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// ListAgentsQuery 用户侧代理列表查询（批次 3.4c）。
type ListAgentsQuery struct {
	Page     int
	PageSize int
	MediumID string
	Status   string
	Keyword  string
}

// List 用户侧代理分页列表；不返回 token_hash/public_key 等敏感字段（DTO 本就无）。
func (s *AgentService) List(ctx context.Context, q ListAgentsQuery) ([]AgentDTO, int64, error) {
	if s == nil || s.agents == nil {
		return nil, 0, apperr.New(apperr.CodeUnavailable, "agent service is not enabled")
	}
	page, pageSize := normalizePage(q.Page, q.PageSize)
	filter := domain.AgentFilter{
		MediumID: strings.TrimSpace(q.MediumID), Status: strings.TrimSpace(q.Status),
		Keyword: strings.TrimSpace(q.Keyword), Limit: pageSize, Offset: (page - 1) * pageSize,
	}
	rows, err := s.agents.List(ctx, filter)
	if err != nil {
		return nil, 0, wrapExecError(err, "list execution agents failed")
	}
	total, err := s.agents.Count(ctx, filter)
	if err != nil {
		return nil, 0, wrapExecError(err, "count execution agents failed")
	}
	out := make([]AgentDTO, 0, len(rows))
	for i := range rows {
		out = append(out, *toAgentDTO(rows[i]))
	}
	return out, total, nil
}

// Get 用户侧代理详情。
func (s *AgentService) Get(ctx context.Context, agentID string) (*AgentDTO, error) {
	if s == nil || s.agents == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "agent service is not enabled")
	}
	agent, err := s.agents.GetByID(ctx, strings.TrimSpace(agentID))
	if err != nil {
		return nil, wrapExecError(err, "get execution agent failed")
	}
	return toAgentDTO(*agent), nil
}

// SetDisabled 禁用/启用代理（批次 3.4c）。禁用立即生效于 lease 资格判定
// （CanLease 要求 disabled=false）；进行中的租约不强制中断，由租约 TTL 与生命周期 worker 兜底。
func (s *AgentService) SetDisabled(ctx context.Context, actor Actor, agentID string, disabled bool) (*AgentDTO, error) {
	if s == nil || s.agents == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "agent service is not enabled")
	}
	agent, err := s.agents.GetByID(ctx, strings.TrimSpace(agentID))
	if err != nil {
		return nil, wrapExecError(err, "get execution agent failed")
	}
	if agent.Disabled == disabled {
		return toAgentDTO(*agent), nil
	}
	agent.Disabled = disabled
	agent.UpdatedAt = s.now()
	if err := s.agents.Update(ctx, agent); err != nil {
		return nil, wrapExecError(err, "toggle execution agent failed")
	}
	action := "agent_enabled"
	if disabled {
		action = "agent_disabled"
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "execution_agent", ResourceID: agent.AgentID, Action: AuditAction(action), UserID: actor.UserID,
		Payload: map[string]any{"agent_id": agent.AgentID, "medium_id": agent.MediumID, "disabled": disabled},
	})
	return toAgentDTO(*agent), nil
}
