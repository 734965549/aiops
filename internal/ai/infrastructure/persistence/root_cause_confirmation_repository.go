package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

type rcConfirmationModel struct {
	database.BaseModel
	ConfirmationID     string     `gorm:"column:confirmation_id;type:varchar(36);uniqueIndex;not null"`
	AlertID            string     `gorm:"column:alert_id;type:varchar(36);not null;index:idx_ai_rc_confirmation_alert,priority:1"`
	RootCauseCode      string     `gorm:"column:root_cause_code;type:varchar(128);not null;default:''"`
	RootCauseStatement string     `gorm:"column:root_cause_statement;type:text;not null;default:''"`
	EvidenceRefs       []byte     `gorm:"column:evidence_refs;type:jsonb;not null;default:'[]'::jsonb"`
	Note               string     `gorm:"column:note;type:text;not null;default:''"`
	Status             string     `gorm:"column:status;type:varchar(16);not null;default:'active';index:idx_ai_rc_confirmation_alert,priority:2"`
	ConfirmedBy        string     `gorm:"column:confirmed_by;type:varchar(64);not null;default:''"`
	ConfirmedByName    string     `gorm:"column:confirmed_by_name;type:varchar(128);not null;default:''"`
	ConfirmedAt        time.Time  `gorm:"column:confirmed_at;not null"`
	RevokedBy          string     `gorm:"column:revoked_by;type:varchar(64);not null;default:''"`
	RevokedAt          *time.Time `gorm:"column:revoked_at"`
}

func (rcConfirmationModel) TableName() string { return "ai_root_cause_confirmation" }

// RCConfirmationRepository 根因人工确认 GORM 仓储（批次 W10c）。
type RCConfirmationRepository struct {
	db *gorm.DB
}

func NewRCConfirmationRepository(db *gorm.DB) *RCConfirmationRepository {
	return &RCConfirmationRepository{db: db}
}

func (r *RCConfirmationRepository) Create(ctx context.Context, c *domain.RootCauseConfirmation) error {
	if r == nil || r.db == nil {
		return errors.New("rc confirmation repository is not configured")
	}
	refs, _ := json.Marshal(c.EvidenceRefs)
	m := rcConfirmationModel{
		ConfirmationID: c.ConfirmationID, AlertID: c.AlertID,
		RootCauseCode: c.RootCauseCode, RootCauseStatement: c.RootCauseStatement,
		EvidenceRefs: refs, Note: c.Note, Status: c.Status,
		ConfirmedBy: c.ConfirmedBy, ConfirmedByName: c.ConfirmedByName, ConfirmedAt: c.ConfirmedAt,
	}
	if err := r.db.WithContext(ctx).Create(&m).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
	}
	c.CreatedAt = m.CreatedAt
	c.UpdatedAt = m.UpdatedAt
	return nil
}

func (r *RCConfirmationRepository) ListByAlert(ctx context.Context, alertID string, includeRevoked bool) ([]domain.RootCauseConfirmation, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("rc confirmation repository is not configured")
	}
	query := r.db.WithContext(ctx).Where("alert_id = ?", strings.TrimSpace(alertID))
	if !includeRevoked {
		query = query.Where("status = ?", domain.RCConfirmationActive)
	}
	var rows []rcConfirmationModel
	if err := query.Order("confirmed_at DESC, id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.RootCauseConfirmation, 0, len(rows))
	for i := range rows {
		out = append(out, *toRCConfirmationDomain(&rows[i]))
	}
	return out, nil
}

func (r *RCConfirmationRepository) GetByID(ctx context.Context, confirmationID string) (*domain.RootCauseConfirmation, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("rc confirmation repository is not configured")
	}
	var m rcConfirmationModel
	err := r.db.WithContext(ctx).Where("confirmation_id = ?", strings.TrimSpace(confirmationID)).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return toRCConfirmationDomain(&m), nil
}

func (r *RCConfirmationRepository) Revoke(ctx context.Context, confirmationID, revokedBy string, at time.Time) error {
	if r == nil || r.db == nil {
		return errors.New("rc confirmation repository is not configured")
	}
	// GORM Updates 走 hook 维护 updated_at；仅 active 可撤销（幂等/防重由应用层先读判定）。
	res := r.db.WithContext(ctx).Model(&rcConfirmationModel{}).
		Where("confirmation_id = ? AND status = ?", strings.TrimSpace(confirmationID), domain.RCConfirmationActive).
		Updates(map[string]any{
			"status":     domain.RCConfirmationRevoked,
			"revoked_by": strings.TrimSpace(revokedBy),
			"revoked_at": at.UTC(),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func toRCConfirmationDomain(m *rcConfirmationModel) *domain.RootCauseConfirmation {
	if m == nil {
		return nil
	}
	refs := []string{}
	_ = json.Unmarshal(m.EvidenceRefs, &refs)
	return &domain.RootCauseConfirmation{
		ConfirmationID: m.ConfirmationID, AlertID: m.AlertID,
		RootCauseCode: m.RootCauseCode, RootCauseStatement: m.RootCauseStatement,
		EvidenceRefs: refs, Note: m.Note, Status: m.Status,
		ConfirmedBy: m.ConfirmedBy, ConfirmedByName: m.ConfirmedByName, ConfirmedAt: m.ConfirmedAt,
		RevokedBy: m.RevokedBy, RevokedAt: m.RevokedAt,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}
