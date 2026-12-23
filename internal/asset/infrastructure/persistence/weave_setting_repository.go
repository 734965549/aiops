package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

// 运行时编织开关仓储（migration 0126）。

type topologyWeaveSettingModel struct {
	database.BaseModel
	SettingID        string `gorm:"column:setting_id;type:varchar(36);not null"`
	WeaveEnabled     bool   `gorm:"column:weave_enabled;not null"`
	LifecycleEnabled bool   `gorm:"column:lifecycle_enabled;not null"`
	UpdatedBy        string `gorm:"column:updated_by;type:varchar(64);not null;default:''"`
}

func (topologyWeaveSettingModel) TableName() string { return "asset_topology_weave_setting" }

// WeaveSettingRepository 运行时编织开关 GORM 仓储。
type WeaveSettingRepository struct {
	db *gorm.DB
}

func NewWeaveSettingRepository(db *gorm.DB) *WeaveSettingRepository {
	return &WeaveSettingRepository{db: db}
}

func (r *WeaveSettingRepository) Get(ctx context.Context) (*domain.WeaveRuntimeSetting, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset weave setting repository is not configured")
	}
	var m topologyWeaveSettingModel
	if err := r.db.WithContext(ctx).
		Where("setting_id = ?", domain.DefaultWeaveSettingID).
		First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	return &domain.WeaveRuntimeSetting{
		SettingID:        m.SettingID,
		WeaveEnabled:     m.WeaveEnabled,
		LifecycleEnabled: m.LifecycleEnabled,
		UpdatedBy:        m.UpdatedBy,
		CreatedAt:        m.CreatedAt,
		UpdatedAt:        m.UpdatedAt,
	}, nil
}

// Upsert 幂等写入运行时开关：存在则更新开关与操作者（显式维护 updated_at），
// 不存在则创建（created_at/updated_at 由 BaseModel hook 填充）。
func (r *WeaveSettingRepository) Upsert(ctx context.Context, setting *domain.WeaveRuntimeSetting) error {
	if r == nil || r.db == nil {
		return errors.New("asset weave setting repository is not configured")
	}
	if setting == nil {
		return errors.New("weave runtime setting is nil")
	}
	settingID := strings.TrimSpace(setting.SettingID)
	if settingID == "" {
		settingID = domain.DefaultWeaveSettingID
	}
	updatedBy := strings.TrimSpace(setting.UpdatedBy)
	now := time.Now().UTC()
	var existing topologyWeaveSettingModel
	err := r.db.WithContext(ctx).Where("setting_id = ?", settingID).First(&existing).Error
	switch {
	case err == nil:
		res := r.db.WithContext(ctx).Model(&topologyWeaveSettingModel{}).
			Where("setting_id = ?", settingID).
			Updates(map[string]any{
				"weave_enabled":     setting.WeaveEnabled,
				"lifecycle_enabled": setting.LifecycleEnabled,
				"updated_by":        updatedBy,
				"updated_at":        now,
			})
		if res.Error != nil {
			return res.Error
		}
		setting.SettingID = settingID
		setting.UpdatedBy = updatedBy
		setting.UpdatedAt = now
		if setting.CreatedAt.IsZero() {
			setting.CreatedAt = existing.CreatedAt
		}
		return nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		m := topologyWeaveSettingModel{
			SettingID:        settingID,
			WeaveEnabled:     setting.WeaveEnabled,
			LifecycleEnabled: setting.LifecycleEnabled,
			UpdatedBy:        updatedBy,
		}
		if err := r.db.WithContext(ctx).Create(&m).Error; err != nil {
			return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
		}
		setting.SettingID = settingID
		setting.UpdatedBy = updatedBy
		setting.CreatedAt = m.CreatedAt
		setting.UpdatedAt = m.UpdatedAt
		return nil
	default:
		return err
	}
}
