package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

// AgentService 执行代理注册与心跳。
type AgentService struct {
	agents   domain.AgentRepository
	media    domain.MediumRepository
	tokens   domain.AgentTokenRepository
	audit    AuditRecorder
	now      func() time.Time
	register func() (string, error)
}

// 批次 10 token 强化策略参数（包级变量以便测试覆盖；生产语义经契约登记）。
var (
	// AgentTokenTTL 新签发 token 硬有效期。
	AgentTokenTTL = 30 * 24 * time.Hour
	// AgentTokenRotationWindow 硬到期前多久触发心跳内主动轮换。
	AgentTokenRotationWindow = 7 * 24 * time.Hour
	// AgentTokenRotationGrace 旧 token 被轮换后的宽限使用期（覆盖在途调用与 agent 持久化窗口）。
	AgentTokenRotationGrace = 72 * time.Hour
	// AgentTokenRemintThrottle 同一 agent 两次铸币的最小间隔——
	// 明文不可重发（服务端只存哈希），病态不切换的 agent 靠节流防铸币风暴。
	AgentTokenRemintThrottle = time.Hour
)

func NewAgentService(agents domain.AgentRepository, media domain.MediumRepository, tokens domain.AgentTokenRepository, audit AuditRecorder) *AgentService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	return &AgentService{
		agents: agents, media: media, tokens: tokens, audit: audit, now: time.Now,
		register: generateAgentToken,
	}
}

type RegisterAgentInput struct {
	AgentID      string
	MediumID     string
	PublicKey    string
	Version      string
	Capabilities []string
}

type RegisterAgentResult struct {
	AgentID    string `json:"agent_id"`
	MediumID   string `json:"medium_id"`
	AgentToken string `json:"agent_token"`
	Status     string `json:"status"`
}

type HeartbeatInput struct {
	Status       string
	RunningTasks int
	FreeSlots    int
	Version      string
	ObservedAt   int64
}

type AgentDTO struct {
	AgentID       string   `json:"agent_id"`
	MediumID      string   `json:"medium_id"`
	Status        string   `json:"status"`
	Version       string   `json:"version,omitempty"`
	Capabilities  []string `json:"capabilities"`
	RunningTasks  int      `json:"running_tasks"`
	FreeSlots     int      `json:"free_slots"`
	LastHeartbeat int64    `json:"last_heartbeat,omitempty"`
	Disabled      bool     `json:"disabled"`
}

func (s *AgentService) Register(ctx context.Context, in RegisterAgentInput) (*RegisterAgentResult, error) {
	if s == nil || s.agents == nil || s.media == nil || s.tokens == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "agent service is not enabled")
	}
	mediumID := strings.TrimSpace(in.MediumID)
	medium, err := s.media.GetByID(ctx, mediumID)
	if err != nil {
		return nil, wrapExecError(err, "load execution medium failed")
	}
	if !medium.Enabled {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "execution medium is disabled")
	}
	agentID := strings.TrimSpace(in.AgentID)
	if agentID == "" {
		agentID = "agent-" + uuid.NewString()
	}
	token, err := s.register()
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "generate agent token failed")
	}
	now := s.now()
	tokenHash := hashAgentToken(token)
	agent := &domain.ExecutionAgent{
		AgentID: agentID, MediumID: mediumID, Status: domain.AgentRegistered,
		PublicKey: strings.TrimSpace(in.PublicKey), TokenHash: tokenHash,
		Version: strings.TrimSpace(in.Version), Capabilities: cloneStringSlice(in.Capabilities),
		FreeSlots: 1, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.agents.Create(ctx, agent); err != nil {
		return nil, wrapExecError(err, "register execution agent failed")
	}
	// 批次 10：token 清单行是鉴权唯一事实源；agent 行 token_hash 仅作回滚安全网。
	tokenRow := &domain.AgentToken{
		TokenRefID: "agtok-" + uuid.NewString(), AgentID: agentID, TokenHash: tokenHash,
		Status: domain.TokenStatusActive, IssuedAt: now, ExpiresAt: now.Add(AgentTokenTTL),
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.tokens.Create(ctx, tokenRow); err != nil {
		return nil, wrapExecError(err, "persist agent token failed")
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "execution_agent", ResourceID: agentID, Action: AuditAgentRegister, UserID: "",
		Payload: map[string]any{"agent_id": agentID, "medium_id": mediumID},
	})
	return &RegisterAgentResult{
		AgentID: agentID, MediumID: mediumID, AgentToken: token, Status: string(domain.AgentRegistered),
	}, nil
}

// Heartbeat 心跳登记+批次 10 轮换评估。presented 为认证通过的 token 记录（可空=未启用轮换链路）。
// 返回 (agent DTO, 轮换结果或 nil, error)；轮换明文仅此响应出现一次。
func (s *AgentService) Heartbeat(ctx context.Context, agentID string, presented *domain.AgentToken, in HeartbeatInput) (*AgentDTO, *TokenRotationOutcome, error) {
	if s == nil || s.agents == nil {
		return nil, nil, apperr.New(apperr.CodeUnavailable, "agent service is not enabled")
	}
	agent, err := s.agents.GetByID(ctx, agentID)
	if err != nil {
		return nil, nil, wrapExecError(err, "load execution agent failed")
	}
	if agent.Disabled {
		return nil, nil, apperr.New(apperr.CodeFailedPrecondition, "execution agent is disabled")
	}
	status := domain.AgentStatus(strings.ToLower(strings.TrimSpace(in.Status)))
	if !status.IsValid() {
		status = domain.AgentOnline
	}
	now := s.now()
	agent.Status = status
	agent.RunningTasks = in.RunningTasks
	if in.FreeSlots > 0 {
		agent.FreeSlots = in.FreeSlots
	}
	if strings.TrimSpace(in.Version) != "" {
		agent.Version = strings.TrimSpace(in.Version)
	}
	agent.LastHeartbeat = &now
	agent.UpdatedAt = now
	if err := s.agents.Update(ctx, agent); err != nil {
		return nil, nil, wrapExecError(err, "update agent heartbeat failed")
	}
	if medium, mErr := s.media.GetByID(ctx, agent.MediumID); mErr == nil && medium != nil {
		medium.HealthStatus = domain.MediumHealthOnline
		medium.UpdatedAt = now
		_ = s.media.Update(ctx, medium)
	}
	rotation, rotErr := s.maybeRotateToken(ctx, agent.AgentID, presented)
	if rotErr != nil {
		// 轮换失败不阻断心跳——保活语义优先；下一心跳窗口重试。
		logger.From(ctx).Warn("agent token rotation deferred", logger.String("agent_id", agent.AgentID), logger.Error(rotErr))
		rotation = nil
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "execution_agent", ResourceID: agent.AgentID, Action: AuditAgentHeartbeat, UserID: "",
		Payload: map[string]any{"status": string(status), "running_tasks": in.RunningTasks},
	})
	return toAgentDTO(*agent), rotation, nil
}

// AuthenticateByToken 批次 10 起以 exec_agent_token 为唯一鉴权事实源：
// 哈希定位 → Usable 语义（status/expiry/grace）→ 加载 agent → disabled 检查。
// 返回 token 记录供心跳轮换判定；调用方不得借此反推明文。
func (s *AgentService) AuthenticateByToken(ctx context.Context, token string) (*domain.ExecutionAgent, *domain.AgentToken, error) {
	if s == nil || s.agents == nil || s.tokens == nil {
		return nil, nil, apperr.New(apperr.CodeUnavailable, "agent service is not enabled")
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, nil, apperr.New(apperr.CodeUnauthenticated, "missing agent token")
	}
	tokenRow, err := s.tokens.GetByTokenHash(ctx, hashAgentToken(token))
	if err != nil {
		return nil, nil, apperr.New(apperr.CodeUnauthenticated, "invalid agent token")
	}
	if !tokenRow.Usable(s.now()) {
		return nil, nil, apperr.New(apperr.CodeUnauthenticated, "agent token expired or revoked")
	}
	agent, err := s.agents.GetByID(ctx, tokenRow.AgentID)
	if err != nil {
		return nil, nil, apperr.New(apperr.CodeUnauthenticated, "invalid agent token")
	}
	if agent.Disabled {
		return nil, nil, apperr.New(apperr.CodeFailedPrecondition, "execution agent is not available")
	}
	return agent, tokenRow, nil
}

func toAgentDTO(agent domain.ExecutionAgent) *AgentDTO {
	dto := &AgentDTO{
		AgentID: agent.AgentID, MediumID: agent.MediumID, Status: string(agent.Status),
		Version: agent.Version, Capabilities: agent.Capabilities,
		RunningTasks: agent.RunningTasks, FreeSlots: agent.FreeSlots, Disabled: agent.Disabled,
	}
	if agent.LastHeartbeat != nil {
		dto.LastHeartbeat = agent.LastHeartbeat.Unix()
	}
	return dto
}

func generateAgentToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "agt_" + hex.EncodeToString(buf), nil
}
