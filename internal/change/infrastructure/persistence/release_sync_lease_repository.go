package persistence

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/734965549/aiops/internal/change/application"
	"gorm.io/gorm"
)

type releaseSyncLeaseModel struct {
	ID            uint64     `gorm:"column:id;primaryKey"`
	SourceID      string     `gorm:"column:source_id"`
	OwnerID       string     `gorm:"column:owner_id"`
	LeaseUntil    time.Time  `gorm:"column:lease_until"`
	LastSuccessAt *time.Time `gorm:"column:last_success_at"`
	LastError     string     `gorm:"column:last_error"`
	CreatedAt     time.Time  `gorm:"column:created_at"`
	UpdatedAt     time.Time  `gorm:"column:updated_at"`
}

func (releaseSyncLeaseModel) TableName() string { return "change_release_sync_lease" }

// ReleaseSyncLeaseRepository 基于 change_release_sync_lease 实现跨实例租约与新鲜度。
// 语义对齐 alert_sync_lease_repository.go：Acquire 原子 UPSERT 只在过期或同 owner 时成功。
type ReleaseSyncLeaseRepository struct {
	db *gorm.DB
}

func NewReleaseSyncLeaseRepository(db *gorm.DB) *ReleaseSyncLeaseRepository {
	return &ReleaseSyncLeaseRepository{db: db}
}

var _ application.ReleaseSyncLeaseStore = (*ReleaseSyncLeaseRepository)(nil)

func (r *ReleaseSyncLeaseRepository) Acquire(ctx context.Context, sourceID, ownerID string, ttl time.Duration) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("release sync lease repository is not configured")
	}
	now := time.Now().UTC()
	until := now.Add(ttl)
	// 租约表是协调数据，不承载业务字段；updated_at 由本语句显式维护。
	res := r.db.WithContext(ctx).Exec(`
INSERT INTO change_release_sync_lease (source_id, owner_id, lease_until, created_at, updated_at)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (source_id) DO UPDATE
SET owner_id = EXCLUDED.owner_id,
    lease_until = EXCLUDED.lease_until,
    updated_at = EXCLUDED.updated_at
WHERE change_release_sync_lease.lease_until <= ? OR change_release_sync_lease.owner_id = ?`,
		sourceID, ownerID, until, now, now, now, ownerID)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

func (r *ReleaseSyncLeaseRepository) Renew(ctx context.Context, sourceID, ownerID string, ttl time.Duration) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("release sync lease repository is not configured")
	}
	now := time.Now().UTC()
	res := r.db.WithContext(ctx).Exec(`
UPDATE change_release_sync_lease
SET lease_until = ?, updated_at = ?
WHERE source_id = ? AND owner_id = ? AND lease_until > ?`,
		now.Add(ttl), now, sourceID, ownerID, now)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// Release 立即放弃租约（保留 last_success_at/last_error 供新鲜度读取）。
func (r *ReleaseSyncLeaseRepository) Release(ctx context.Context, sourceID, ownerID string) error {
	if r == nil || r.db == nil {
		return errors.New("release sync lease repository is not configured")
	}
	now := time.Now().UTC()
	return r.db.WithContext(ctx).Exec(`
UPDATE change_release_sync_lease
SET lease_until = ?, updated_at = ?
WHERE source_id = ? AND owner_id = ?`,
		now, now, sourceID, ownerID).Error
}

// MarkResult 条件更新仅在租约仍归 ownerID 且未过期时生效，防止旧 worker 覆盖新结果。
func (r *ReleaseSyncLeaseRepository) MarkResult(ctx context.Context, sourceID, ownerID string, at time.Time, success bool, detail string) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("release sync lease repository is not configured")
	}
	now := time.Now().UTC()
	var res *gorm.DB
	if success {
		res = r.db.WithContext(ctx).Exec(`
UPDATE change_release_sync_lease
SET last_success_at = ?, last_error = '', updated_at = ?
WHERE source_id = ? AND owner_id = ? AND lease_until > ?`,
			at.UTC(), now, sourceID, ownerID, now)
	} else {
		res = r.db.WithContext(ctx).Exec(`
UPDATE change_release_sync_lease
SET last_error = ?, updated_at = ?
WHERE source_id = ? AND owner_id = ? AND lease_until > ?`,
			truncateReleaseError(detail), now, sourceID, ownerID, now)
	}
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

func (r *ReleaseSyncLeaseRepository) Freshness(ctx context.Context, sourceID string) (*application.ReleaseSyncFreshness, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("release sync lease repository is not configured")
	}
	var row releaseSyncLeaseModel
	err := r.db.WithContext(ctx).Where("source_id = ?", sourceID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &application.ReleaseSyncFreshness{
		LastSuccessAt: row.LastSuccessAt, LastError: row.LastError, UpdatedAt: row.UpdatedAt,
	}, nil
}

func truncateReleaseError(detail string) string {
	const maxRunes = 500
	if utf8.RuneCountInString(detail) <= maxRunes {
		return detail
	}
	runes := []rune(detail)
	return string(runes[:maxRunes])
}
