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

type leaseModel struct {
	database.BaseModel
	LeaseID    string     `gorm:"column:lease_id;type:varchar(64);uniqueIndex;not null"`
	TaskID     string     `gorm:"column:task_id;type:varchar(36);not null;index"`
	StepID     string     `gorm:"column:step_id;type:varchar(36);not null"`
	AgentID    string     `gorm:"column:agent_id;type:varchar(64);not null;index"`
	MediumID   string     `gorm:"column:medium_id;type:varchar(64);not null"`
	Status     string     `gorm:"column:status;type:varchar(16);not null;default:'active'"`
	ExpiresAt  time.Time  `gorm:"column:expires_at;not null"`
	ReleasedAt *time.Time `gorm:"column:released_at"`
}

func (leaseModel) TableName() string { return "exec_lease" }

type LeaseRepository struct{ db *gorm.DB }

func NewLeaseRepository(db *gorm.DB) *LeaseRepository { return &LeaseRepository{db: db} }

func (r *LeaseRepository) Create(ctx context.Context, lease *domain.ExecutionLease) error {
	if r == nil || r.db == nil || lease == nil {
		return errors.New("lease repository is not configured")
	}
	m := toLeaseModel(lease)
	if err := r.db.WithContext(ctx).Create(m).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
	}
	fillLeaseFromModel(lease, m)
	return nil
}

func (r *LeaseRepository) Update(ctx context.Context, lease *domain.ExecutionLease) error {
	if r == nil || r.db == nil || lease == nil {
		return errors.New("lease repository is not configured")
	}
	m := toLeaseModel(lease)
	// map 更新而非 struct 更新（批次 L5b 修复）：GORM struct Updates 跳过零值字段，
	// map 键全量入 SET；updated_at 由 GORM AutoUpdateTime 约定自动追加。
	res := r.db.WithContext(ctx).Model(&leaseModel{}).Where("lease_id = ?", lease.LeaseID).Updates(map[string]any{
		"task_id":     m.TaskID,
		"step_id":     m.StepID,
		"agent_id":    m.AgentID,
		"medium_id":   m.MediumID,
		"status":      m.Status,
		"expires_at":  m.ExpiresAt,
		"released_at": m.ReleasedAt,
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *LeaseRepository) GetByID(ctx context.Context, leaseID string) (*domain.ExecutionLease, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("lease repository is not configured")
	}
	var m leaseModel
	if err := r.db.WithContext(ctx).Where("lease_id = ?", strings.TrimSpace(leaseID)).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	out := toLeaseDomain(&m)
	return &out, nil
}

func (r *LeaseRepository) GetActiveByTask(ctx context.Context, taskID string) (*domain.ExecutionLease, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("lease repository is not configured")
	}
	var m leaseModel
	if err := r.db.WithContext(ctx).
		Where("task_id = ? AND status = ?", strings.TrimSpace(taskID), string(domain.LeaseActive)).
		Order("created_at DESC").
		First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	out := toLeaseDomain(&m)
	return &out, nil
}

// RenewActive 原子条件续期：单条 UPDATE 携带 status/expires_at 守卫，
// 与生命周期 worker 回收的竞态由数据库行锁语义收口——回收先落库则续期零行失败，
// 续期先落库则回收扫描的 expires_at 口径随事务可见性推进，不产生复活窗口。
func (r *LeaseRepository) RenewActive(ctx context.Context, leaseID string, newExpiresAt, now time.Time) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("lease repository is not configured")
	}
	res := r.db.WithContext(ctx).Model(&leaseModel{}).
		Where("lease_id = ? AND status = ? AND expires_at > ?",
			strings.TrimSpace(leaseID), string(domain.LeaseActive), now).
		Updates(map[string]any{"expires_at": newExpiresAt, "updated_at": now})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// ReleaseIfExpired 原子条件回收：与 RenewActive 对称——续期先落库则回收零行跳过，
// 回收先落库则续期零行失败，两方向都不产生状态覆盖窗口。
func (r *LeaseRepository) ReleaseIfExpired(ctx context.Context, leaseID string, releasedAt, now time.Time) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("lease repository is not configured")
	}
	res := r.db.WithContext(ctx).Model(&leaseModel{}).
		Where("lease_id = ? AND status = ? AND expires_at <= ?",
			strings.TrimSpace(leaseID), string(domain.LeaseActive), now).
		Updates(map[string]any{"status": string(domain.LeaseReleased), "released_at": releasedAt, "updated_at": now})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// ListExpiredActive 返回 active 且已过期的租约（按过期时间升序，确定重派顺序）。
func (r *LeaseRepository) ListExpiredActive(ctx context.Context, now time.Time) ([]domain.ExecutionLease, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("lease repository is not configured")
	}
	var rows []leaseModel
	if err := r.db.WithContext(ctx).
		Where("status = ? AND expires_at <= ?", string(domain.LeaseActive), now).
		Order("expires_at ASC, id ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.ExecutionLease, 0, len(rows))
	for i := range rows {
		out = append(out, toLeaseDomain(&rows[i]))
	}
	return out, nil
}

func toLeaseModel(lease *domain.ExecutionLease) *leaseModel {
	return &leaseModel{
		LeaseID: lease.LeaseID, TaskID: lease.TaskID, StepID: lease.StepID,
		AgentID: lease.AgentID, MediumID: lease.MediumID, Status: string(lease.Status),
		ExpiresAt: lease.ExpiresAt, ReleasedAt: lease.ReleasedAt,
	}
}

func toLeaseDomain(m *leaseModel) domain.ExecutionLease {
	return domain.ExecutionLease{
		LeaseID: m.LeaseID, TaskID: m.TaskID, StepID: m.StepID, AgentID: m.AgentID,
		MediumID: m.MediumID, Status: domain.LeaseStatus(m.Status),
		ExpiresAt: m.ExpiresAt, ReleasedAt: m.ReleasedAt,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

func fillLeaseFromModel(lease *domain.ExecutionLease, m *leaseModel) {
	lease.CreatedAt = m.CreatedAt
	lease.UpdatedAt = m.UpdatedAt
}
