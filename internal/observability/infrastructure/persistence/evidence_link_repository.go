package persistence

import (
	"context"
	"errors"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
	"github.com/734965549/aiops/pkg/database"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type evidenceLinkModel struct {
	database.BaseModel
	LinkID      string `gorm:"column:link_id;type:varchar(64);uniqueIndex;not null"`
	EvidenceID  string `gorm:"column:evidence_id;type:varchar(64);not null;index:idx_obs_evidence_link_evidence"`
	SubjectType string `gorm:"column:subject_type;type:varchar(32);not null"`
	SubjectID   string `gorm:"column:subject_id;type:varchar(64);not null"`
	Relation    string `gorm:"column:relation;type:varchar(32);not null"`
}

func (evidenceLinkModel) TableName() string { return "obs_evidence_link" }

type EvidenceLinkRepository struct {
	db *gorm.DB
}

func NewEvidenceLinkRepository(db *gorm.DB) *EvidenceLinkRepository {
	return &EvidenceLinkRepository{db: db}
}

// Link 写入证据-主体关联；按 (evidence_id, subject_type, subject_id, relation) 幂等。
func (r *EvidenceLinkRepository) Link(ctx context.Context, link *domain.EvidenceLink) error {
	if r == nil || r.db == nil {
		return errors.New("observability evidence link repository is not configured")
	}
	if link == nil {
		return errors.New("evidence link is nil")
	}
	if strings.TrimSpace(link.EvidenceID) == "" || strings.TrimSpace(link.SubjectType) == "" ||
		strings.TrimSpace(link.SubjectID) == "" || strings.TrimSpace(link.Relation) == "" {
		return errors.New("evidence link fields are incomplete")
	}
	if link.LinkID == "" {
		link.LinkID = "evl-" + uuid.NewString()
	}
	m := evidenceLinkModel{
		LinkID:      link.LinkID,
		EvidenceID:  link.EvidenceID,
		SubjectType: link.SubjectType,
		SubjectID:   link.SubjectID,
		Relation:    link.Relation,
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "evidence_id"}, {Name: "subject_type"}, {Name: "subject_id"}, {Name: "relation"}},
		DoNothing: true,
	}).Create(&m).Error
}

func (r *EvidenceLinkRepository) ListBySubject(ctx context.Context, subjectType, subjectID string) ([]*domain.EvidenceLink, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("observability evidence link repository is not configured")
	}
	var rows []evidenceLinkModel
	if err := r.db.WithContext(ctx).
		Where("subject_type = ? AND subject_id = ?", subjectType, subjectID).
		Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*domain.EvidenceLink, 0, len(rows))
	for i := range rows {
		out = append(out, &domain.EvidenceLink{
			LinkID:      rows[i].LinkID,
			EvidenceID:  rows[i].EvidenceID,
			SubjectType: rows[i].SubjectType,
			SubjectID:   rows[i].SubjectID,
			Relation:    rows[i].Relation,
		})
	}
	return out, nil
}
