// Package persistence 审批引擎 GORM 持久化实现（批次 W4a）。
package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/approval/application"
	"github.com/734965549/aiops/internal/approval/domain"
	"gorm.io/gorm"
)

type requestModel struct {
	ID              uint64     `gorm:"column:id;primaryKey"`
	ApprovalID      string     `gorm:"column:approval_id"`
	ObjectType      string     `gorm:"column:object_type"`
	ObjectID        string     `gorm:"column:object_id"`
	Title           string     `gorm:"column:title"`
	Reason          string     `gorm:"column:reason"`
	RiskLevel       string     `gorm:"column:risk_level"`
	Status          string     `gorm:"column:status"`
	CurrentStep     int        `gorm:"column:current_step"`
	ApplicantID     string     `gorm:"column:applicant_id"`
	ApplicantName   string     `gorm:"column:applicant_name"`
	DecidedBy       string     `gorm:"column:decided_by"`
	DecidedAt       *time.Time `gorm:"column:decided_at"`
	DecisionComment string     `gorm:"column:decision_comment"`
	CreatedAt       time.Time  `gorm:"column:created_at"`
	UpdatedAt       time.Time  `gorm:"column:updated_at"`
}

func (requestModel) TableName() string { return "approval_request" }

type stepModel struct {
	ID         uint64     `gorm:"column:id;primaryKey"`
	ApprovalID string     `gorm:"column:approval_id"`
	StepNo     int        `gorm:"column:step_no"`
	ApproverID string     `gorm:"column:approver_id"`
	Status     string     `gorm:"column:status"`
	Comment    string     `gorm:"column:comment"`
	DecidedBy  string     `gorm:"column:decided_by"`
	DecidedAt  *time.Time `gorm:"column:decided_at"`
	CreatedAt  time.Time  `gorm:"column:created_at"`
	UpdatedAt  time.Time  `gorm:"column:updated_at"`
}

func (stepModel) TableName() string { return "approval_step" }

type Repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Create(ctx context.Context, req *domain.Request, steps []domain.Step) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(toRequestModel(req)).Error; err != nil {
			return err
		}
		for i := range steps {
			if err := tx.Create(toStepModel(&steps[i])).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *Repository) Update(ctx context.Context, req *domain.Request) error {
	res := r.db.WithContext(ctx).Model(&requestModel{}).
		Where("approval_id = ?", req.ApprovalID).
		Updates(map[string]any{
			"status": string(req.Status), "current_step": req.CurrentStep,
			"decided_by": req.DecidedBy, "decided_at": req.DecidedAt,
			"decision_comment": req.DecisionComment, "updated_at": req.UpdatedAt,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *Repository) UpdateStep(ctx context.Context, step *domain.Step) error {
	res := r.db.WithContext(ctx).Model(&stepModel{}).
		Where("approval_id = ? AND step_no = ?", step.ApprovalID, step.StepNo).
		Updates(map[string]any{
			"status": string(step.Status), "comment": step.Comment,
			"decided_by": step.DecidedBy, "decided_at": step.DecidedAt, "updated_at": step.UpdatedAt,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *Repository) GetByID(ctx context.Context, approvalID string) (*domain.Request, error) {
	var m requestModel
	err := r.db.WithContext(ctx).Where("approval_id = ?", approvalID).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return toRequestDomain(&m), nil
}

func (r *Repository) List(ctx context.Context, filter application.Filter) ([]domain.Request, error) {
	var models []requestModel
	q := r.applyFilter(r.db.WithContext(ctx), filter)
	err := q.Order("id DESC").Offset(filter.Offset).Limit(filter.Limit).Find(&models).Error
	if err != nil {
		return nil, err
	}
	out := make([]domain.Request, 0, len(models))
	for i := range models {
		out = append(out, *toRequestDomain(&models[i]))
	}
	return out, nil
}

func (r *Repository) Count(ctx context.Context, filter application.Filter) (int64, error) {
	var total int64
	q := r.applyFilter(r.db.WithContext(ctx).Model(&requestModel{}), filter)
	err := q.Count(&total).Error
	return total, err
}

func (r *Repository) applyFilter(q *gorm.DB, filter application.Filter) *gorm.DB {
	if v := strings.TrimSpace(filter.Status); v != "" {
		q = q.Where("status = ?", v)
	}
	if v := strings.TrimSpace(filter.ObjectType); v != "" {
		q = q.Where("object_type = ?", v)
	}
	if v := strings.TrimSpace(filter.ObjectID); v != "" {
		q = q.Where("object_id = ?", v)
	}
	if v := strings.TrimSpace(filter.ApplicantID); v != "" {
		q = q.Where("applicant_id = ?", v)
	}
	if v := strings.TrimSpace(filter.Keyword); v != "" {
		q = q.Where("title ILIKE ?", "%"+v+"%")
	}
	if v := strings.TrimSpace(filter.ApproverID); v != "" {
		// 待我审批：存在该用户为审批人的 pending 步骤，且为审批单当前步骤。
		q = q.Where(`EXISTS (
			SELECT 1 FROM approval_step s
			WHERE s.approval_id = approval_request.approval_id
			  AND s.step_no = approval_request.current_step
			  AND s.status = 'pending'
			  AND (s.approver_id = ? OR s.approver_id = '')
		)`, v)
	}
	return q
}

func (r *Repository) ListSteps(ctx context.Context, approvalID string) ([]domain.Step, error) {
	var models []stepModel
	err := r.db.WithContext(ctx).Where("approval_id = ?", approvalID).Order("step_no ASC").Find(&models).Error
	if err != nil {
		return nil, err
	}
	out := make([]domain.Step, 0, len(models))
	for i := range models {
		out = append(out, *toStepDomain(&models[i]))
	}
	return out, nil
}

func (r *Repository) HasPendingForObject(ctx context.Context, objectType domain.ObjectType, objectID string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&requestModel{}).
		Where("object_type = ? AND object_id = ? AND status = ?", string(objectType), objectID, string(domain.StatusPending)).
		Count(&count).Error
	return count > 0, err
}

func toRequestModel(req *domain.Request) *requestModel {
	return &requestModel{
		ApprovalID: req.ApprovalID, ObjectType: string(req.ObjectType), ObjectID: req.ObjectID,
		Title: req.Title, Reason: req.Reason, RiskLevel: string(req.RiskLevel),
		Status: string(req.Status), CurrentStep: req.CurrentStep,
		ApplicantID: req.ApplicantID, ApplicantName: req.ApplicantName,
		DecidedBy: req.DecidedBy, DecidedAt: req.DecidedAt, DecisionComment: req.DecisionComment,
		CreatedAt: req.CreatedAt, UpdatedAt: req.UpdatedAt,
	}
}

func toStepModel(step *domain.Step) *stepModel {
	return &stepModel{
		ApprovalID: step.ApprovalID, StepNo: step.StepNo, ApproverID: step.ApproverID,
		Status: string(step.Status), Comment: step.Comment,
		DecidedBy: step.DecidedBy, DecidedAt: step.DecidedAt,
		CreatedAt: step.CreatedAt, UpdatedAt: step.UpdatedAt,
	}
}

func toRequestDomain(m *requestModel) *domain.Request {
	return &domain.Request{
		ApprovalID: m.ApprovalID, ObjectType: domain.ObjectType(m.ObjectType), ObjectID: m.ObjectID,
		Title: m.Title, Reason: m.Reason, RiskLevel: domain.RiskLevel(m.RiskLevel),
		Status: domain.Status(m.Status), CurrentStep: m.CurrentStep,
		ApplicantID: m.ApplicantID, ApplicantName: m.ApplicantName,
		DecidedBy: m.DecidedBy, DecidedAt: m.DecidedAt, DecisionComment: m.DecisionComment,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

func toStepDomain(m *stepModel) *domain.Step {
	return &domain.Step{
		ApprovalID: m.ApprovalID, StepNo: m.StepNo, ApproverID: m.ApproverID,
		Status: domain.Status(m.Status), Comment: m.Comment,
		DecidedBy: m.DecidedBy, DecidedAt: m.DecidedAt,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}
