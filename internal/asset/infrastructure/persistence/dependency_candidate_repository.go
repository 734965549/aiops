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

type dependencyCandidateModel struct {
	database.BaseModel
	CandidateID         string     `gorm:"column:candidate_id;type:varchar(36);not null"`
	SourceResourceID    string     `gorm:"column:source_resource_id;type:varchar(36);not null"`
	TargetResourceID    string     `gorm:"column:target_resource_id;type:varchar(36);not null"`
	RelationType        string     `gorm:"column:relation_type;type:varchar(32);not null"`
	Status              string     `gorm:"column:status;type:varchar(16);not null"`
	Confidence          string     `gorm:"column:confidence;type:varchar(16);not null"`
	EvidenceRefs        []byte     `gorm:"column:evidence_refs;type:jsonb;not null"`
	FirstSeenAt         time.Time  `gorm:"column:first_seen_at;not null"`
	LastSeenAt          time.Time  `gorm:"column:last_seen_at;not null"`
	ObservationCount    int        `gorm:"column:observation_count;not null"`
	SourceTypes         []byte     `gorm:"column:source_types;type:jsonb;not null"`
	ConflictReason      *string    `gorm:"column:conflict_reason;type:text"`
	ConfirmedRelationID *string    `gorm:"column:confirmed_relation_id;type:varchar(36)"`
	ConfirmedBy         *string    `gorm:"column:confirmed_by;type:varchar(64)"`
	ConfirmedAt         *time.Time `gorm:"column:confirmed_at"`
	RejectedBy          *string    `gorm:"column:rejected_by;type:varchar(64)"`
	RejectedAt          *time.Time `gorm:"column:rejected_at"`
	RejectReason        *string    `gorm:"column:reject_reason;type:text"`
}

func (dependencyCandidateModel) TableName() string { return "asset_dependency_candidate" }

// DependencyCandidateRepository 候选 GORM 仓储。
type DependencyCandidateRepository struct {
	db *gorm.DB
}

func NewDependencyCandidateRepository(db *gorm.DB) *DependencyCandidateRepository {
	return &DependencyCandidateRepository{db: db}
}

func (r *DependencyCandidateRepository) Create(ctx context.Context, candidate *domain.DependencyCandidate) error {
	if r == nil || r.db == nil {
		return errors.New("asset dependency candidate repository is not configured")
	}
	if candidate == nil {
		return errors.New("dependency candidate is nil")
	}
	model, err := toDependencyCandidateModel(candidate)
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

func (r *DependencyCandidateRepository) GetByID(ctx context.Context, id string) (*domain.DependencyCandidate, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset dependency candidate repository is not configured")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, domain.ErrNotFound
	}
	var model dependencyCandidateModel
	if err := r.db.WithContext(ctx).Where("candidate_id = ?", id).First(&model).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	out := toDependencyCandidateDomain(&model)
	return &out, nil
}

func (r *DependencyCandidateRepository) GetByPair(ctx context.Context, sourceResourceID, targetResourceID, relationType string) (*domain.DependencyCandidate, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("asset dependency candidate repository is not configured")
	}
	var model dependencyCandidateModel
	err := r.db.WithContext(ctx).
		Where("source_resource_id = ? AND target_resource_id = ? AND relation_type = ?", sourceResourceID, targetResourceID, relationType).
		First(&model).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	out := toDependencyCandidateDomain(&model)
	return &out, nil
}

func (r *DependencyCandidateRepository) Update(ctx context.Context, candidate *domain.DependencyCandidate) error {
	if r == nil || r.db == nil {
		return errors.New("asset dependency candidate repository is not configured")
	}
	if candidate == nil || strings.TrimSpace(candidate.ID) == "" {
		return errors.New("dependency candidate is nil")
	}
	evidenceRefs, err := marshalDependencyEvidenceRefs(candidate.EvidenceRefs)
	if err != nil {
		return err
	}
	sourceTypes, err := marshalDependencySourceTypes(candidate.SourceTypes)
	if err != nil {
		return err
	}
	res := r.db.WithContext(ctx).Model(&dependencyCandidateModel{}).Where("candidate_id = ?", candidate.ID).Updates(map[string]any{
		"status":                candidate.Status,
		"confidence":            candidate.Confidence,
		"evidence_refs":         evidenceRefs,
		"first_seen_at":         candidate.FirstSeenAt,
		"last_seen_at":          candidate.LastSeenAt,
		"observation_count":     candidate.ObservationCount,
		"source_types":          sourceTypes,
		"conflict_reason":       nullableDependencyString(candidate.ConflictReason),
		"confirmed_relation_id": nullableDependencyString(candidate.ConfirmedRelationID),
		"confirmed_by":          nullableDependencyString(candidate.ConfirmedBy),
		"confirmed_at":          candidate.ConfirmedAt,
		"rejected_by":           nullableDependencyString(candidate.RejectedBy),
		"rejected_at":           candidate.RejectedAt,
		"reject_reason":         nullableDependencyString(candidate.RejectReason),
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	var model dependencyCandidateModel
	if err := r.db.WithContext(ctx).Where("candidate_id = ?", candidate.ID).First(&model).Error; err != nil {
		return err
	}
	candidate.UpdatedAt = model.UpdatedAt
	return nil
}

func (r *DependencyCandidateRepository) List(ctx context.Context, filter domain.DependencyCandidateFilter) ([]domain.DependencyCandidate, int64, error) {
	if r == nil || r.db == nil {
		return nil, 0, errors.New("asset dependency candidate repository is not configured")
	}
	q := r.db.WithContext(ctx).Model(&dependencyCandidateModel{})
	if status := strings.TrimSpace(filter.Status); status != "" {
		q = q.Where("status = ?", status)
	}
	if targetID := strings.TrimSpace(filter.TargetResourceID); targetID != "" {
		q = q.Where("target_resource_id = ?", targetID)
	}
	if filter.LastSeenBefore != nil {
		q = q.Where("last_seen_at < ?", *filter.LastSeenBefore)
	}
	if applicationID := strings.TrimSpace(filter.ApplicationID); applicationID != "" {
		q = q.Where(`candidate_id IN (
			SELECT dc.candidate_id
			FROM asset_dependency_candidate dc
			JOIN asset_resource sr ON sr.resource_id = dc.source_resource_id
			JOIN asset_resource tr ON tr.resource_id = dc.target_resource_id
			WHERE sr.application_id = ? OR tr.application_id = ?
		)`, applicationID, applicationID)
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
	var rows []dependencyCandidateModel
	if err := q.Order("last_seen_at DESC, id DESC").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]domain.DependencyCandidate, 0, len(rows))
	for i := range rows {
		out = append(out, toDependencyCandidateDomain(&rows[i]))
	}
	return out, total, nil
}

func toDependencyCandidateModel(candidate *domain.DependencyCandidate) (dependencyCandidateModel, error) {
	evidenceRefs, err := marshalDependencyEvidenceRefs(candidate.EvidenceRefs)
	if err != nil {
		return dependencyCandidateModel{}, err
	}
	sourceTypes, err := marshalDependencySourceTypes(candidate.SourceTypes)
	if err != nil {
		return dependencyCandidateModel{}, err
	}
	return dependencyCandidateModel{
		CandidateID:         candidate.ID,
		SourceResourceID:    candidate.SourceResourceID,
		TargetResourceID:    candidate.TargetResourceID,
		RelationType:        candidate.RelationType,
		Status:              candidate.Status,
		Confidence:          candidate.Confidence,
		EvidenceRefs:        evidenceRefs,
		FirstSeenAt:         candidate.FirstSeenAt,
		LastSeenAt:          candidate.LastSeenAt,
		ObservationCount:    candidate.ObservationCount,
		SourceTypes:         sourceTypes,
		ConflictReason:      nullableDependencyString(candidate.ConflictReason),
		ConfirmedRelationID: nullableDependencyString(candidate.ConfirmedRelationID),
		ConfirmedBy:         nullableDependencyString(candidate.ConfirmedBy),
		ConfirmedAt:         candidate.ConfirmedAt,
		RejectedBy:          nullableDependencyString(candidate.RejectedBy),
		RejectedAt:          candidate.RejectedAt,
		RejectReason:        nullableDependencyString(candidate.RejectReason),
	}, nil
}

func toDependencyCandidateDomain(model *dependencyCandidateModel) domain.DependencyCandidate {
	if model == nil {
		return domain.DependencyCandidate{}
	}
	return domain.DependencyCandidate{
		ID:                  model.CandidateID,
		SourceResourceID:    model.SourceResourceID,
		TargetResourceID:    model.TargetResourceID,
		RelationType:        model.RelationType,
		Status:              model.Status,
		Confidence:          model.Confidence,
		EvidenceRefs:        unmarshalDependencyEvidenceRefs(model.EvidenceRefs),
		FirstSeenAt:         model.FirstSeenAt,
		LastSeenAt:          model.LastSeenAt,
		ObservationCount:    model.ObservationCount,
		SourceTypes:         unmarshalDependencySourceTypes(model.SourceTypes),
		ConflictReason:      dependencyStringValue(model.ConflictReason),
		ConfirmedRelationID: dependencyStringValue(model.ConfirmedRelationID),
		ConfirmedBy:         dependencyStringValue(model.ConfirmedBy),
		ConfirmedAt:         model.ConfirmedAt,
		RejectedBy:          dependencyStringValue(model.RejectedBy),
		RejectedAt:          model.RejectedAt,
		RejectReason:        dependencyStringValue(model.RejectReason),
		CreatedAt:           model.CreatedAt,
		UpdatedAt:           model.UpdatedAt,
	}
}

func marshalDependencyEvidenceRefs(values []domain.DependencyEvidenceRef) ([]byte, error) {
	if len(values) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal(values)
}

func unmarshalDependencyEvidenceRefs(data []byte) []domain.DependencyEvidenceRef {
	if len(data) == 0 {
		return []domain.DependencyEvidenceRef{}
	}
	var values []domain.DependencyEvidenceRef
	if err := json.Unmarshal(data, &values); err != nil {
		return []domain.DependencyEvidenceRef{}
	}
	return values
}

func marshalDependencySourceTypes(values []string) ([]byte, error) {
	values = domain.NormalizeDependencySourceTypes(values)
	if len(values) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal(values)
}

func unmarshalDependencySourceTypes(data []byte) []string {
	if len(data) == 0 {
		return []string{}
	}
	var values []string
	if err := json.Unmarshal(data, &values); err != nil {
		return []string{}
	}
	return domain.NormalizeDependencySourceTypes(values)
}

func nullableDependencyString(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

func dependencyStringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
