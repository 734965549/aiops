package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/734965549/aiops/internal/runbook/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

type stepModel struct {
	database.BaseModel
	StepID            string `gorm:"column:step_id;type:varchar(36);uniqueIndex;not null"`
	TemplateID        string `gorm:"column:template_id;type:varchar(36);not null;index"`
	StepOrder         int    `gorm:"column:step_order;not null"`
	Name              string `gorm:"column:name;type:varchar(255);not null"`
	ActionType        string `gorm:"column:action_type;type:varchar(64);not null"`
	RiskLevel         string `gorm:"column:risk_level;type:varchar(16);not null"`
	DryRunSupported   bool   `gorm:"column:dry_run_supported;not null;default:false"`
	DefaultDryRun     bool   `gorm:"column:default_dry_run;not null;default:false"`
	ParameterSchema   []byte `gorm:"column:parameter_schema;type:jsonb;not null;default:'{}'::jsonb"`
	DefaultParameters []byte `gorm:"column:default_parameters;type:jsonb;not null;default:'{}'::jsonb"`
	RollbackPlan      []byte `gorm:"column:rollback_plan;type:jsonb;not null;default:'{}'::jsonb"`
	TimeoutSeconds    int    `gorm:"column:timeout_seconds;not null;default:300"`
	CommandSpecID     string `gorm:"column:command_spec_id;type:varchar(64);not null;default:''"`
	MediumSelector    []byte `gorm:"column:medium_selector;type:jsonb;not null;default:'{}'::jsonb"`
	DependsOn         []byte `gorm:"column:depends_on;type:jsonb;not null;default:'[]'::jsonb"`
	ContinueOnFail    bool   `gorm:"column:continue_on_fail;not null;default:false"`
	ConditionExpr     []byte `gorm:"column:condition_expr;type:jsonb;not null;default:'{}'::jsonb"`
}

func (stepModel) TableName() string { return "runbook_step" }

type StepRepository struct {
	db *gorm.DB
}

func NewStepRepository(db *gorm.DB) *StepRepository {
	return &StepRepository{db: db}
}

func (r *StepRepository) Create(ctx context.Context, step *domain.Step) error {
	if r == nil || r.db == nil {
		return errors.New("runbook step repository is not configured")
	}
	return createStep(ctx, r.db.WithContext(ctx), step)
}

func createStep(_ context.Context, db *gorm.DB, step *domain.Step) error {
	if step == nil {
		return errors.New("step is nil")
	}
	m, err := toStepModel(step)
	if err != nil {
		return err
	}
	if err := db.Create(m).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
	}
	step.CreatedAt = m.CreatedAt
	step.UpdatedAt = m.UpdatedAt
	return nil
}

func (r *StepRepository) Update(ctx context.Context, step *domain.Step) error {
	if r == nil || r.db == nil {
		return errors.New("runbook step repository is not configured")
	}
	if step == nil {
		return errors.New("step is nil")
	}
	m, err := toStepModel(step)
	if err != nil {
		return err
	}
	// map 更新而非 struct 更新（批次 L5b 修复）：GORM struct Updates 跳过零值字段——
	// dry_run_supported/default_dry_run 置 false、command_spec_id 清空（摘除步骤
	// Agent 能力）、depends_on 清空等此前全部静默不入 SET 子句。map 键全量入 SET，
	// 零值语义可持久化；updated_at 由 GORM AutoUpdateTime 约定自动追加。
	res := r.db.WithContext(ctx).Model(&stepModel{}).Where("step_id = ?", step.ID).Updates(map[string]any{
		"step_order":         m.StepOrder,
		"name":               m.Name,
		"action_type":        m.ActionType,
		"risk_level":         m.RiskLevel,
		"dry_run_supported":  m.DryRunSupported,
		"default_dry_run":    m.DefaultDryRun,
		"parameter_schema":   m.ParameterSchema,
		"default_parameters": m.DefaultParameters,
		"rollback_plan":      m.RollbackPlan,
		"timeout_seconds":    m.TimeoutSeconds,
		"command_spec_id":    m.CommandSpecID,
		"medium_selector":    m.MediumSelector,
		"depends_on":         m.DependsOn,
		"continue_on_fail":   m.ContinueOnFail,
		"condition_expr":     m.ConditionExpr,
	})
	if res.Error != nil {
		return database.MapUniqueViolation(res.Error, domain.ErrAlreadyExists)
	}
	if res.RowsAffected == 0 {
		return domain.ErrStepNotFound
	}
	return nil
}

func (r *StepRepository) DeleteByTemplateID(ctx context.Context, templateID string) error {
	if r == nil || r.db == nil {
		return errors.New("runbook step repository is not configured")
	}
	return r.db.WithContext(ctx).Where("template_id = ?", strings.TrimSpace(templateID)).Delete(&stepModel{}).Error
}

func (r *StepRepository) ListByTemplateID(ctx context.Context, templateID string) ([]domain.Step, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("runbook step repository is not configured")
	}
	var rows []stepModel
	if err := r.db.WithContext(ctx).
		Where("template_id = ?", strings.TrimSpace(templateID)).
		Order("step_order ASC, id ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Step, 0, len(rows))
	for _, row := range rows {
		out = append(out, toStepDomain(&row))
	}
	return out, nil
}

func toStepModel(step *domain.Step) (*stepModel, error) {
	schema, err := marshalAnyMap(step.ParameterSchema)
	if err != nil {
		return nil, err
	}
	defaults, err := marshalAnyMap(step.DefaultParameters)
	if err != nil {
		return nil, err
	}
	rollback, err := marshalAnyMap(step.RollbackPlan)
	if err != nil {
		return nil, err
	}
	condition, err := marshalAnyMap(step.Condition)
	if err != nil {
		return nil, err
	}
	return &stepModel{
		StepID:            step.ID,
		TemplateID:        step.TemplateID,
		StepOrder:         step.StepOrder,
		Name:              step.Name,
		ActionType:        string(step.ActionType),
		RiskLevel:         string(step.RiskLevel),
		DryRunSupported:   step.DryRunSupported,
		DefaultDryRun:     step.DefaultDryRun,
		ParameterSchema:   schema,
		DefaultParameters: defaults,
		RollbackPlan:      rollback,
		TimeoutSeconds:    step.TimeoutSeconds,
		CommandSpecID:     step.CommandSpecID,
		MediumSelector:    marshalSelector(step.MediumSelector),
		DependsOn:         marshalIntSlice(step.DependsOn),
		ContinueOnFail:    step.ContinueOnFail,
		ConditionExpr:     condition,
	}, nil
}

func toStepDomain(m *stepModel) domain.Step {
	return domain.Step{
		ID:                m.StepID,
		TemplateID:        m.TemplateID,
		StepOrder:         m.StepOrder,
		Name:              m.Name,
		ActionType:        domain.ActionType(m.ActionType),
		RiskLevel:         domain.RiskLevel(m.RiskLevel),
		DryRunSupported:   m.DryRunSupported,
		DefaultDryRun:     m.DefaultDryRun,
		ParameterSchema:   unmarshalAnyMap(m.ParameterSchema),
		DefaultParameters: unmarshalAnyMap(m.DefaultParameters),
		RollbackPlan:      unmarshalAnyMap(m.RollbackPlan),
		TimeoutSeconds:    m.TimeoutSeconds,
		CommandSpecID:     m.CommandSpecID,
		MediumSelector:    unmarshalSelector(m.MediumSelector),
		DependsOn:         unmarshalIntSlice(m.DependsOn),
		ContinueOnFail:    m.ContinueOnFail,
		Condition:         unmarshalAnyMap(m.ConditionExpr),
		CreatedAt:         m.CreatedAt,
		UpdatedAt:         m.UpdatedAt,
	}
}

// marshalSelector 序列化介体选择器；零值写 {}。
func marshalSelector(s domain.MediumSelector) []byte {
	if s.IsZero() {
		return []byte("{}")
	}
	data, err := json.Marshal(s)
	if err != nil {
		return []byte("{}")
	}
	return data
}

func unmarshalSelector(data []byte) domain.MediumSelector {
	s := domain.MediumSelector{}
	if len(data) > 0 {
		_ = json.Unmarshal(data, &s)
	}
	return s
}
