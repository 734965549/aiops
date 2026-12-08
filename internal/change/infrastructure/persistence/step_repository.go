// 发布步骤 GORM 持久化（批次 W4c）。
package persistence

import (
	"context"
	"time"

	"github.com/734965549/aiops/internal/change/domain"
	"gorm.io/gorm"
)

type stepModel struct {
	ID                uint64     `gorm:"column:id;primaryKey"`
	ChangeID          string     `gorm:"column:change_id"`
	StepNo            int        `gorm:"column:step_no"`
	Name              string     `gorm:"column:name"`
	BatchLabel        string     `gorm:"column:batch_label"`
	PauseBefore       bool       `gorm:"column:pause_before"`
	Status            string     `gorm:"column:status"`
	RunbookTemplateID string     `gorm:"column:runbook_template_id"`
	TargetType        string     `gorm:"column:target_type"`
	TargetID          string     `gorm:"column:target_id"`
	TargetName        string     `gorm:"column:target_name"`
	ExecTaskID        string     `gorm:"column:exec_task_id"`
	CompletedAt       *time.Time `gorm:"column:completed_at"`
	CreatedAt         time.Time  `gorm:"column:created_at"`
	UpdatedAt         time.Time  `gorm:"column:updated_at"`
}

func (stepModel) TableName() string { return "change_release_step" }

// StepRepository 步骤仓储（独立于主 Repository 装配，保持单一职责）。
type StepRepository struct {
	db *gorm.DB
}

func NewStepRepository(db *gorm.DB) *StepRepository {
	return &StepRepository{db: db}
}

func (r *StepRepository) ReplaceSteps(ctx context.Context, changeID string, steps []domain.ReleaseStep) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("change_id = ?", changeID).Delete(&stepModel{}).Error; err != nil {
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

func (r *StepRepository) ListSteps(ctx context.Context, changeID string) ([]domain.ReleaseStep, error) {
	var models []stepModel
	err := r.db.WithContext(ctx).Where("change_id = ?", changeID).Order("step_no ASC").Find(&models).Error
	if err != nil {
		return nil, err
	}
	out := make([]domain.ReleaseStep, 0, len(models))
	for i := range models {
		out = append(out, *toStepDomain(&models[i]))
	}
	return out, nil
}

func (r *StepRepository) UpdateStep(ctx context.Context, step *domain.ReleaseStep) error {
	res := r.db.WithContext(ctx).Model(&stepModel{}).
		Where("change_id = ? AND step_no = ?", step.ChangeID, step.StepNo).
		Updates(map[string]any{
			"status": string(step.Status), "exec_task_id": step.ExecTaskID,
			"completed_at": step.CompletedAt, "updated_at": step.UpdatedAt,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func toStepModel(s *domain.ReleaseStep) *stepModel {
	return &stepModel{
		ChangeID: s.ChangeID, StepNo: s.StepNo, Name: s.Name, BatchLabel: s.BatchLabel,
		PauseBefore: s.PauseBefore, Status: string(s.Status),
		RunbookTemplateID: s.RunbookTemplateID,
		TargetType:        s.TargetType, TargetID: s.TargetID, TargetName: s.TargetName,
		ExecTaskID: s.ExecTaskID, CompletedAt: s.CompletedAt,
		CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	}
}

func toStepDomain(m *stepModel) *domain.ReleaseStep {
	return &domain.ReleaseStep{
		ChangeID: m.ChangeID, StepNo: m.StepNo, Name: m.Name, BatchLabel: m.BatchLabel,
		PauseBefore: m.PauseBefore, Status: domain.StepStatus(m.Status),
		RunbookTemplateID: m.RunbookTemplateID,
		TargetType:        m.TargetType, TargetID: m.TargetID, TargetName: m.TargetName,
		ExecTaskID: m.ExecTaskID, CompletedAt: m.CompletedAt,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}
