package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

type serviceIdentityAutomationModel struct {
	database.BaseModel
	BatchID         string     `gorm:"column:batch_id;type:varchar(36);not null"`
	IdentityID      string     `gorm:"column:identity_id;type:varchar(36);not null"`
	IdentityName    string     `gorm:"column:identity_name;type:varchar(255);not null"`
	Status          string     `gorm:"column:status;type:varchar(32);not null"`
	DecisionPayload []byte     `gorm:"column:decision_payload;type:jsonb;not null"`
	ApplicationID   *string    `gorm:"column:application_id;type:varchar(36)"`
	ResourceID      *string    `gorm:"column:resource_id;type:varchar(36)"`
	ErrorMessage    *string    `gorm:"column:error_message;type:text"`
	CreatedBy       string     `gorm:"column:created_by;type:varchar(64);not null"`
	RolledBackBy    *string    `gorm:"column:rolled_back_by;type:varchar(64)"`
	RolledBackAt    *time.Time `gorm:"column:rolled_back_at"`
}

func (serviceIdentityAutomationModel) TableName() string { return "asset_service_identity_automation" }

type ServiceIdentityAutomationRepository struct{ db *gorm.DB }

func NewServiceIdentityAutomationRepository(db *gorm.DB) *ServiceIdentityAutomationRepository {
	return &ServiceIdentityAutomationRepository{db: db}
}

func (r *ServiceIdentityAutomationRepository) Create(ctx context.Context, batch *domain.ServiceIdentityAutomationBatch) error {
	if r == nil || r.db == nil || batch == nil {
		return errors.New("service identity automation repository is not configured")
	}
	payload, err := json.Marshal(batch.DecisionPayload)
	if err != nil {
		return err
	}
	row := serviceIdentityAutomationModel{
		BatchID: batch.ID, IdentityID: batch.IdentityID, IdentityName: batch.IdentityName,
		Status: batch.Status, DecisionPayload: payload,
		ApplicationID: nullableDependencyString(batch.ApplicationID), ResourceID: nullableDependencyString(batch.ResourceID),
		ErrorMessage: nullableDependencyString(batch.ErrorMessage), CreatedBy: batch.CreatedBy,
	}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
	}
	batch.CreatedAt, batch.UpdatedAt = row.CreatedAt, row.UpdatedAt
	return nil
}

func (r *ServiceIdentityAutomationRepository) GetByID(ctx context.Context, batchID string) (*domain.ServiceIdentityAutomationBatch, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("service identity automation repository is not configured")
	}
	var row serviceIdentityAutomationModel
	if err := r.db.WithContext(ctx).Where("batch_id = ?", strings.TrimSpace(batchID)).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	out := serviceIdentityAutomationDomain(&row)
	return &out, nil
}

// GetLatestByIdentity 按创建时间倒序取该身份最近一次判定批次。
func (r *ServiceIdentityAutomationRepository) GetLatestByIdentity(ctx context.Context, identityID string) (*domain.ServiceIdentityAutomationBatch, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("service identity automation repository is not configured")
	}
	var row serviceIdentityAutomationModel
	if err := r.db.WithContext(ctx).Where("identity_id = ?", strings.TrimSpace(identityID)).
		Order("created_at DESC, id DESC").First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	out := serviceIdentityAutomationDomain(&row)
	return &out, nil
}

func (r *ServiceIdentityAutomationRepository) Update(ctx context.Context, batch *domain.ServiceIdentityAutomationBatch) error {
	if r == nil || r.db == nil || batch == nil {
		return errors.New("service identity automation repository is not configured")
	}
	res := r.db.WithContext(ctx).Model(&serviceIdentityAutomationModel{}).Where("batch_id = ?", batch.ID).Updates(map[string]any{
		"updated_at": time.Now().UTC(), "status": batch.Status,
		"application_id": nullableDependencyString(batch.ApplicationID), "resource_id": nullableDependencyString(batch.ResourceID),
		"error_message": nullableDependencyString(batch.ErrorMessage), "rolled_back_by": nullableDependencyString(batch.RolledBackBy), "rolled_back_at": batch.RolledBackAt,
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *ServiceIdentityAutomationRepository) List(ctx context.Context, limit, offset int) ([]domain.ServiceIdentityAutomationBatch, int64, error) {
	if r == nil || r.db == nil {
		return nil, 0, errors.New("service identity automation repository is not configured")
	}
	if limit <= 0 {
		limit = 20
	}
	var total int64
	q := r.db.WithContext(ctx).Model(&serviceIdentityAutomationModel{})
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []serviceIdentityAutomationModel
	if err := q.Order("created_at DESC, id DESC").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]domain.ServiceIdentityAutomationBatch, 0, len(rows))
	for i := range rows {
		out = append(out, serviceIdentityAutomationDomain(&rows[i]))
	}
	return out, total, nil
}

func serviceIdentityAutomationDomain(row *serviceIdentityAutomationModel) domain.ServiceIdentityAutomationBatch {
	payload := map[string]any{}
	_ = json.Unmarshal(row.DecisionPayload, &payload)
	return domain.ServiceIdentityAutomationBatch{
		ID: row.BatchID, IdentityID: row.IdentityID, IdentityName: row.IdentityName,
		Status: row.Status, DecisionPayload: payload,
		ApplicationID: dependencyStringValue(row.ApplicationID), ResourceID: dependencyStringValue(row.ResourceID),
		ErrorMessage: dependencyStringValue(row.ErrorMessage), CreatedBy: row.CreatedBy,
		RolledBackBy: dependencyStringValue(row.RolledBackBy), RolledBackAt: row.RolledBackAt,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}
