package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/identity/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

// userMFAModel / userMFABackupCodeModel 迁移 0107 表映射（iam_user_mfa / iam_user_mfa_backup_code）。
type userMFAModel struct {
	database.BaseModel
	UserID              string     `gorm:"column:user_id;type:varchar(36);uniqueIndex;not null"`
	Status              string     `gorm:"column:status;type:varchar(16);not null;default:'pending'"`
	TOTPSecretEncrypted []byte     `gorm:"column:totp_secret_encrypted;type:bytea;not null"`
	EnabledAt           *time.Time `gorm:"column:enabled_at"`
}

func (userMFAModel) TableName() string { return "iam_user_mfa" }

type userMFABackupCodeModel struct {
	database.BaseModel
	UserID   string     `gorm:"column:user_id;type:varchar(36);not null;index"`
	CodeHash string     `gorm:"column:code_hash;type:varchar(64);not null"`
	UsedAt   *time.Time `gorm:"column:used_at"`
}

func (userMFABackupCodeModel) TableName() string { return "iam_user_mfa_backup_code" }

// UserMFARepository MFA 仓储 GORM 实现。
type UserMFARepository struct {
	db *gorm.DB
}

func NewUserMFARepository(db *gorm.DB) *UserMFARepository {
	return &UserMFARepository{db: db}
}

func (r *UserMFARepository) GetByUserID(ctx context.Context, userID string) (*domain.UserMFA, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, nil
	}
	var row userMFAModel
	err := r.db.WithContext(ctx).Where("user_id = ?", userID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &domain.UserMFA{
		UserID:              row.UserID,
		Status:              domain.MFAStatus(row.Status),
		TOTPSecretEncrypted: append([]byte(nil), row.TOTPSecretEncrypted...),
		EnabledAt:           row.EnabledAt,
		CreatedAt:           row.CreatedAt,
		UpdatedAt:           row.UpdatedAt,
	}, nil
}

func (r *UserMFARepository) UpsertPending(ctx context.Context, mfa *domain.UserMFA) error {
	if mfa == nil || strings.TrimSpace(mfa.UserID) == "" || len(mfa.TOTPSecretEncrypted) == 0 {
		return errors.New("mfa entity invalid")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing userMFAModel
		err := tx.Where("user_id = ?", mfa.UserID).First(&existing).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			row := userMFAModel{
				UserID:              mfa.UserID,
				Status:              string(domain.MFAStatusPending),
				TOTPSecretEncrypted: mfa.TOTPSecretEncrypted,
			}
			return tx.Create(&row).Error
		case err != nil:
			return err
		default:
			return tx.Model(&userMFAModel{}).Where("user_id = ?", mfa.UserID).Updates(map[string]any{
				"status":                string(domain.MFAStatusPending),
				"totp_secret_encrypted": mfa.TOTPSecretEncrypted,
				"enabled_at":            nil,
			}).Error
		}
	})
}

func (r *UserMFARepository) MarkEnabled(ctx context.Context, userID string, enabledAt time.Time) error {
	res := r.db.WithContext(ctx).Model(&userMFAModel{}).
		Where("user_id = ? AND status = ?", userID, string(domain.MFAStatusPending)).
		Updates(map[string]any{
			"status":     string(domain.MFAStatusEnabled),
			"enabled_at": enabledAt,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errors.New("mfa enrollment not pending")
	}
	return nil
}

func (r *UserMFARepository) DeleteByUserID(ctx context.Context, userID string) error {
	return r.db.WithContext(ctx).Where("user_id = ?", userID).Delete(&userMFAModel{}).Error
}

func (r *UserMFARepository) ReplaceBackupCodes(ctx context.Context, userID string, hashes []string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("user_id = ?", userID).Delete(&userMFABackupCodeModel{}).Error; err != nil {
			return err
		}
		for _, hash := range hashes {
			row := userMFABackupCodeModel{UserID: userID, CodeHash: hash}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *UserMFARepository) ConsumeBackupCode(ctx context.Context, userID, codeHash string, usedAt time.Time) (bool, error) {
	// 原子消费：仅未消费行可更新，天然幂等防重放。
	res := r.db.WithContext(ctx).Model(&userMFABackupCodeModel{}).
		Where("user_id = ? AND code_hash = ? AND used_at IS NULL", userID, codeHash).
		Updates(map[string]any{"used_at": usedAt})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

func (r *UserMFARepository) CountUnusedBackupCodes(ctx context.Context, userID string) (int, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&userMFABackupCodeModel{}).
		Where("user_id = ? AND used_at IS NULL", userID).
		Count(&count).Error
	return int(count), err
}

func (r *UserMFARepository) DeleteBackupCodes(ctx context.Context, userID string) error {
	return r.db.WithContext(ctx).Where("user_id = ?", userID).Delete(&userMFABackupCodeModel{}).Error
}

var _ domain.UserMFARepository = (*UserMFARepository)(nil)
