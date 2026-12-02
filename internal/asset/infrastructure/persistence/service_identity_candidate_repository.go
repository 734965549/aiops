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

type serviceIdentityCandidateModel struct {
	database.BaseModel
	IdentityID              string     `gorm:"column:identity_id;type:varchar(36);not null"`
	IdentityName            string     `gorm:"column:identity_name;type:varchar(255);not null"`
	Status                  string     `gorm:"column:status;type:varchar(16);not null"`
	EvidenceRefs            []byte     `gorm:"column:evidence_refs;type:jsonb;not null"`
	FirstSeenAt             time.Time  `gorm:"column:first_seen_at;not null"`
	LastSeenAt              time.Time  `gorm:"column:last_seen_at;not null"`
	ObservationCount        int        `gorm:"column:observation_count;not null"`
	RegisteredApplicationID *string    `gorm:"column:registered_application_id;type:varchar(36)"`
	RegisteredResourceID    *string    `gorm:"column:registered_resource_id;type:varchar(36)"`
	RegisteredBy            *string    `gorm:"column:registered_by;type:varchar(64)"`
	RegisteredAt            *time.Time `gorm:"column:registered_at"`
	IgnoredBy               *string    `gorm:"column:ignored_by;type:varchar(64)"`
	IgnoredAt               *time.Time `gorm:"column:ignored_at"`
	IgnoreReason            *string    `gorm:"column:ignore_reason;type:varchar(256)"`
	LastVerification        []byte     `gorm:"column:last_verification;type:jsonb"`
}

func (serviceIdentityCandidateModel) TableName() string { return "asset_service_identity_candidate" }

// ServiceIdentityCandidateRepository 服务身份候选 GORM 仓储。
type ServiceIdentityCandidateRepository struct {
	db *gorm.DB
}

func NewServiceIdentityCandidateRepository(db *gorm.DB) *ServiceIdentityCandidateRepository {
	return &ServiceIdentityCandidateRepository{db: db}
}

func (r *ServiceIdentityCandidateRepository) Create(ctx context.Context, candidate *domain.ServiceIdentityCandidate) error {
	if r == nil || r.db == nil {
		return errors.New("service identity candidate repository is not configured")
	}
	if candidate == nil {
		return errors.New("service identity candidate is nil")
	}
	model, err := toServiceIdentityCandidateModel(candidate)
	if err != nil {
		return err
	}
	if err := r.db.WithContext(ctx).Create(&model).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
	}
	candidate.CreatedAt = model.CreatedAt
	candidate.UpdatedAt = model.UpdatedAt
	return nil
}

func (r *ServiceIdentityCandidateRepository) GetByID(ctx context.Context, id string) (*domain.ServiceIdentityCandidate, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("service identity candidate repository is not configured")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, domain.ErrNotFound
	}
	var model serviceIdentityCandidateModel
	if err := r.db.WithContext(ctx).Where("identity_id = ?", id).First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	out := toServiceIdentityCandidateDomain(&model)
	return &out, nil
}

func (r *ServiceIdentityCandidateRepository) GetByName(ctx context.Context, identityName string) (*domain.ServiceIdentityCandidate, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("service identity candidate repository is not configured")
	}
	identityName = strings.TrimSpace(identityName)
	if identityName == "" {
		return nil, domain.ErrNotFound
	}
	var model serviceIdentityCandidateModel
	if err := r.db.WithContext(ctx).Where("identity_name = ?", identityName).First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	out := toServiceIdentityCandidateDomain(&model)
	return &out, nil
}

func (r *ServiceIdentityCandidateRepository) Update(ctx context.Context, candidate *domain.ServiceIdentityCandidate) error {
	if r == nil || r.db == nil {
		return errors.New("service identity candidate repository is not configured")
	}
	if candidate == nil || strings.TrimSpace(candidate.ID) == "" {
		return errors.New("service identity candidate is nil")
	}
	evidenceRefs, err := marshalServiceIdentityEvidenceRefs(candidate.EvidenceRefs)
	if err != nil {
		return err
	}
	lastVerification, err := marshalServiceIdentityVerification(candidate.LastVerification)
	if err != nil {
		return err
	}
	res := r.db.WithContext(ctx).Model(&serviceIdentityCandidateModel{}).
		Where("identity_id = ? AND updated_at = ?", candidate.ID, candidate.UpdatedAt).
		Updates(map[string]any{
			"updated_at":                time.Now().UTC(),
			"status":                    candidate.Status,
			"evidence_refs":             evidenceRefs,
			"first_seen_at":             candidate.FirstSeenAt,
			"last_seen_at":              candidate.LastSeenAt,
			"observation_count":         candidate.ObservationCount,
			"registered_application_id": nullableDependencyString(candidate.RegisteredApplicationID),
			"registered_resource_id":    nullableDependencyString(candidate.RegisteredResourceID),
			"registered_by":             nullableDependencyString(candidate.RegisteredBy),
			"registered_at":             candidate.RegisteredAt,
			"ignored_by":                nullableDependencyString(candidate.IgnoredBy),
			"ignored_at":                candidate.IgnoredAt,
			"ignore_reason":             nullableDependencyString(candidate.IgnoreReason),
			"last_verification":         lastVerification,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		var count int64
		if err := r.db.WithContext(ctx).Model(&serviceIdentityCandidateModel{}).Where("identity_id = ?", candidate.ID).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return domain.ErrNotFound
		}
		return domain.ErrAlreadyExists
	}
	var model serviceIdentityCandidateModel
	if err := r.db.WithContext(ctx).Where("identity_id = ?", candidate.ID).First(&model).Error; err != nil {
		return err
	}
	candidate.UpdatedAt = model.UpdatedAt
	return nil
}

func (r *ServiceIdentityCandidateRepository) List(ctx context.Context, filter domain.ServiceIdentityCandidateFilter) ([]domain.ServiceIdentityCandidate, int64, error) {
	if r == nil || r.db == nil {
		return nil, 0, errors.New("service identity candidate repository is not configured")
	}
	q := r.db.WithContext(ctx).Model(&serviceIdentityCandidateModel{})
	if status := strings.TrimSpace(filter.Status); status != "" {
		q = q.Where("status = ?", status)
	}
	if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
		q = q.Where("identity_name ILIKE ?", "%"+escapeLikePattern(keyword)+"%")
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	var rows []serviceIdentityCandidateModel
	if err := q.Order("last_seen_at DESC, id DESC").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]domain.ServiceIdentityCandidate, 0, len(rows))
	for i := range rows {
		out = append(out, toServiceIdentityCandidateDomain(&rows[i]))
	}
	return out, total, nil
}

func toServiceIdentityCandidateModel(candidate *domain.ServiceIdentityCandidate) (serviceIdentityCandidateModel, error) {
	evidenceRefs, err := marshalServiceIdentityEvidenceRefs(candidate.EvidenceRefs)
	if err != nil {
		return serviceIdentityCandidateModel{}, err
	}
	lastVerification, err := marshalServiceIdentityVerification(candidate.LastVerification)
	if err != nil {
		return serviceIdentityCandidateModel{}, err
	}
	return serviceIdentityCandidateModel{
		IdentityID:              candidate.ID,
		IdentityName:            candidate.IdentityName,
		Status:                  candidate.Status,
		EvidenceRefs:            evidenceRefs,
		FirstSeenAt:             candidate.FirstSeenAt,
		LastSeenAt:              candidate.LastSeenAt,
		ObservationCount:        candidate.ObservationCount,
		RegisteredApplicationID: nullableDependencyString(candidate.RegisteredApplicationID),
		RegisteredResourceID:    nullableDependencyString(candidate.RegisteredResourceID),
		RegisteredBy:            nullableDependencyString(candidate.RegisteredBy),
		RegisteredAt:            candidate.RegisteredAt,
		IgnoredBy:               nullableDependencyString(candidate.IgnoredBy),
		IgnoredAt:               candidate.IgnoredAt,
		IgnoreReason:            nullableDependencyString(candidate.IgnoreReason),
		LastVerification:        lastVerification,
	}, nil
}

func toServiceIdentityCandidateDomain(model *serviceIdentityCandidateModel) domain.ServiceIdentityCandidate {
	if model == nil {
		return domain.ServiceIdentityCandidate{}
	}
	return domain.ServiceIdentityCandidate{
		ID:                      model.IdentityID,
		IdentityName:            model.IdentityName,
		Status:                  model.Status,
		EvidenceRefs:            unmarshalServiceIdentityEvidenceRefs(model.EvidenceRefs),
		FirstSeenAt:             model.FirstSeenAt,
		LastSeenAt:              model.LastSeenAt,
		ObservationCount:        model.ObservationCount,
		RegisteredApplicationID: dependencyStringValue(model.RegisteredApplicationID),
		RegisteredResourceID:    dependencyStringValue(model.RegisteredResourceID),
		RegisteredBy:            dependencyStringValue(model.RegisteredBy),
		RegisteredAt:            model.RegisteredAt,
		IgnoredBy:               dependencyStringValue(model.IgnoredBy),
		IgnoredAt:               model.IgnoredAt,
		IgnoreReason:            dependencyStringValue(model.IgnoreReason),
		LastVerification:        unmarshalServiceIdentityVerification(model.LastVerification),
		CreatedAt:               model.CreatedAt,
		UpdatedAt:               model.UpdatedAt,
	}
}

func marshalServiceIdentityEvidenceRefs(values []domain.ServiceIdentityEvidenceRef) ([]byte, error) {
	if len(values) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal(values)
}

func unmarshalServiceIdentityEvidenceRefs(data []byte) []domain.ServiceIdentityEvidenceRef {
	if len(data) == 0 {
		return []domain.ServiceIdentityEvidenceRef{}
	}
	var values []domain.ServiceIdentityEvidenceRef
	if err := json.Unmarshal(data, &values); err != nil {
		return []domain.ServiceIdentityEvidenceRef{}
	}
	return values
}

func marshalServiceIdentityVerification(snapshot *domain.ServiceIdentityVerificationSnapshot) ([]byte, error) {
	if snapshot == nil {
		return nil, nil
	}
	return json.Marshal(snapshot)
}

func unmarshalServiceIdentityVerification(data []byte) *domain.ServiceIdentityVerificationSnapshot {
	if len(data) == 0 {
		return nil
	}
	var snapshot domain.ServiceIdentityVerificationSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil
	}
	return &snapshot
}
