package domain

import "time"

// AgentStatus 执行代理状态。
type AgentStatus string

const (
	AgentRegistered AgentStatus = "registered"
	AgentOnline     AgentStatus = "online"
	AgentDraining   AgentStatus = "draining"
	AgentOffline    AgentStatus = "offline"
	AgentUnhealthy  AgentStatus = "unhealthy"
	AgentDisabled   AgentStatus = "disabled"
)

func (s AgentStatus) IsValid() bool {
	switch s {
	case AgentRegistered, AgentOnline, AgentDraining, AgentOffline, AgentUnhealthy, AgentDisabled:
		return true
	default:
		return false
	}
}

func (s AgentStatus) CanLease() bool {
	return s == AgentOnline
}

// ExecutionAgent 部署在介体上的执行代理。
type ExecutionAgent struct {
	AgentID       string
	MediumID      string
	Status        AgentStatus
	PublicKey     string
	TokenHash     string
	Version       string
	Capabilities  []string
	RunningTasks  int
	FreeSlots     int
	LastHeartbeat *time.Time
	Disabled      bool
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// AgentTokenStatus 批次 10：token 生命周期状态。
type AgentTokenStatus string

const (
	TokenStatusActive     AgentTokenStatus = "active"
	TokenStatusSuperseded AgentTokenStatus = "superseded"
	TokenStatusRevoked    AgentTokenStatus = "revoked"
)

func (s AgentTokenStatus) IsValid() bool {
	switch s {
	case TokenStatusActive, TokenStatusSuperseded, TokenStatusRevoked:
		return true
	default:
		return false
	}
}

// AgentToken 批次 10：agent 认证 token 清单项。
// token_hash 仅存哈希，明文仅签发时在内存/响应/0600 文件出现。
// 验证规则（语义钉扎）：status != revoked 且 now < expires_at 且
// （grace_expires_at 为空或 now < grace_expires_at）——superseded 是轮换宽限语义。
type AgentToken struct {
	TokenRefID     string
	AgentID        string
	TokenHash      string
	Status         AgentTokenStatus
	IssuedAt       time.Time
	ExpiresAt      time.Time
	GraceExpiresAt *time.Time
	ReplacedBy     string
	RevokedAt      *time.Time
	RevokeReason   string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Usable 判定 token 当前是否可用于认证（语义钉扎见类型注释）。
func (t *AgentToken) Usable(now time.Time) bool {
	if t == nil || t.Status == TokenStatusRevoked || !t.Status.IsValid() {
		return false
	}
	if !now.Before(t.ExpiresAt) {
		return false
	}
	if t.GraceExpiresAt != nil && !now.Before(*t.GraceExpiresAt) {
		return false
	}
	return true
}
