package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

type agentTokenModel struct {
	database.BaseModel
	TokenRefID     string     `gorm:"column:token_ref_id;type:varchar(64);uniqueIndex;not null"`
	AgentID        string     `gorm:"column:agent_id;type:varchar(64);not null;index"`
	TokenHash      string     `gorm:"column:token_hash;type:varchar(128);uniqueIndex;not null"`
	Status         string     `gorm:"column:status;type:varchar(16);not null;default:'active'"`
	IssuedAt       time.Time  `gorm:"column:issued_at;not null"`
	ExpiresAt      time.Time  `gorm:"column:expires_at;not null"`
	GraceExpiresAt *time.Time `gorm:"column:grace_expires_at"`
	ReplacedBy     string     `gorm:"column:replaced_by;type:varchar(64);not null;default:''"`
	RevokedAt      *time.Time `gorm:"column:revoked_at"`
	RevokeReason   string     `gorm:"column:revoke_reason;type:varchar(256);not null;default:''"`
}

func (agentTokenModel) TableName() string { return "exec_agent_token" }

// AgentTokenRepository 批次 10：exec_agent_token GORM 实现。
type AgentTokenRepository struct{ db *gorm.DB }

func NewAgentTokenRepository(db *gorm.DB) *AgentTokenRepository {
	return &AgentTokenRepository{db: db}
}

func (r *AgentTokenRepository) Create(ctx context.Context, token *domain.AgentToken) error {
	if r == nil || r.db == nil || token == nil {
		return errors.New("agent token repository is not configured")
	}
	m := toAgentTokenModel(token)
	if err := r.db.WithContext(ctx).Create(m).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
	}
	token.CreatedAt = m.CreatedAt
	token.UpdatedAt = m.UpdatedAt
	return nil
}

func (r *AgentTokenRepository) Update(ctx context.Context, token *domain.AgentToken) error {
	if r == nil || r.db == nil || token == nil {
		return errors.New("agent token repository is not configured")
	}
	m := toAgentTokenModel(token)
	// map 更新而非 struct 更新（批次 L5b 修复）：GORM struct Updates 跳过零值字段——
	// grace_expires_at/replaced_by 清空类语义在 struct 模式下静默不入 SET 子句。
	// map 键全量入 SET；updated_at 由 GORM AutoUpdateTime 约定自动追加。
	res := r.db.WithContext(ctx).Model(&agentTokenModel{}).
		Where("token_ref_id = ?", token.TokenRefID).Updates(map[string]any{
		"agent_id":         m.AgentID,
		"token_hash":       m.TokenHash,
		"status":           m.Status,
		"issued_at":        m.IssuedAt,
		"expires_at":       m.ExpiresAt,
		"grace_expires_at": m.GraceExpiresAt,
		"replaced_by":      m.ReplacedBy,
		"revoked_at":       m.RevokedAt,
		"revoke_reason":    m.RevokeReason,
	})
	if res.Error != nil {
		return database.MapUniqueViolation(res.Error, domain.ErrAlreadyExists)
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *AgentTokenRepository) GetByTokenHash(ctx context.Context, tokenHash string) (*domain.AgentToken, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("agent token repository is not configured")
	}
	var m agentTokenModel
	if err := r.db.WithContext(ctx).Where("token_hash = ?", strings.TrimSpace(tokenHash)).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	out := toAgentTokenDomain(&m)
	return &out, nil
}

func (r *AgentTokenRepository) ListByAgent(ctx context.Context, agentID string) ([]domain.AgentToken, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("agent token repository is not configured")
	}
	var models []agentTokenModel
	if err := r.db.WithContext(ctx).Where("agent_id = ?", strings.TrimSpace(agentID)).
		Order("issued_at DESC").Find(&models).Error; err != nil {
		return nil, err
	}
	out := make([]domain.AgentToken, 0, len(models))
	for i := range models {
		out = append(out, toAgentTokenDomain(&models[i]))
	}
	return out, nil
}

func toAgentTokenModel(t *domain.AgentToken) *agentTokenModel {
	return &agentTokenModel{
		TokenRefID:     strings.TrimSpace(t.TokenRefID),
		AgentID:        strings.TrimSpace(t.AgentID),
		TokenHash:      strings.TrimSpace(t.TokenHash),
		Status:         string(t.Status),
		IssuedAt:       t.IssuedAt,
		ExpiresAt:      t.ExpiresAt,
		GraceExpiresAt: t.GraceExpiresAt,
		ReplacedBy:     strings.TrimSpace(t.ReplacedBy),
		RevokedAt:      t.RevokedAt,
		RevokeReason:   t.RevokeReason,
	}
}

func toAgentTokenDomain(m *agentTokenModel) domain.AgentToken {
	return domain.AgentToken{
		TokenRefID:     m.TokenRefID,
		AgentID:        m.AgentID,
		TokenHash:      m.TokenHash,
		Status:         domain.AgentTokenStatus(m.Status),
		IssuedAt:       m.IssuedAt,
		ExpiresAt:      m.ExpiresAt,
		GraceExpiresAt: m.GraceExpiresAt,
		ReplacedBy:     m.ReplacedBy,
		RevokedAt:      m.RevokedAt,
		RevokeReason:   m.RevokeReason,
		CreatedAt:      m.CreatedAt,
		UpdatedAt:      m.UpdatedAt,
	}
}
