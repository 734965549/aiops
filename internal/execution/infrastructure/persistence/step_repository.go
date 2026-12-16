package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type stepModel struct {
	database.BaseModel
	StepID          string     `gorm:"column:step_id;type:varchar(36);uniqueIndex;not null"`
	TaskID          string     `gorm:"column:task_id;type:varchar(36);not null;index"`
	StepOrder       int        `gorm:"column:step_order;not null"`
	Name            string     `gorm:"column:name;type:varchar(255);not null"`
	ActionType      string     `gorm:"column:action_type;type:varchar(64);not null"`
	Status          string     `gorm:"column:status;type:varchar(32);not null"`
	Phase           string     `gorm:"column:phase;type:varchar(16);not null;default:'forward'"`
	RunbookStepID   string     `gorm:"column:runbook_step_id;type:varchar(36);not null;default:''"`
	Parameters      []byte     `gorm:"column:parameters;type:jsonb;not null;default:'{}'::jsonb"`
	RiskLevel       string     `gorm:"column:risk_level;type:varchar(16);not null;default:''"`
	DryRun          bool       `gorm:"column:dry_run;not null;default:false"`
	RollbackPlan    []byte     `gorm:"column:rollback_plan;type:jsonb;not null;default:'{}'::jsonb"`
	TimeoutSeconds  int        `gorm:"column:timeout_seconds;not null;default:0"`
	CommandSpecID   string     `gorm:"column:command_spec_id;type:varchar(64);not null;default:''"`
	CommandTemplate string     `gorm:"column:command_template;type:text;not null;default:''"`
	MediumID        string     `gorm:"column:medium_id;type:varchar(36);not null;default:''"`
	DependsOn       []byte     `gorm:"column:depends_on;type:jsonb;not null;default:'[]'::jsonb"`
	ContinueOnFail  bool       `gorm:"column:continue_on_fail;not null;default:false"`
	Attempt         int        `gorm:"column:attempt;not null;default:1"`
	ConditionExpr   []byte     `gorm:"column:condition_expr;type:jsonb;not null;default:'{}'::jsonb"`
	Arguments       []byte     `gorm:"column:arguments;type:jsonb;not null;default:'{}'::jsonb"`
	OutputRedaction []byte     `gorm:"column:output_redaction;type:jsonb;not null;default:'{}'::jsonb"`
	WorkingDir      string     `gorm:"column:working_dir;type:varchar(256);not null;default:''"`
	RequiresTTY     bool       `gorm:"column:requires_tty;not null;default:false"`
	Output          []byte     `gorm:"column:output;type:jsonb;not null;default:'{}'::jsonb"`
	ErrorMessage    string     `gorm:"column:error_message;type:text;not null;default:''"`
	StartedAt       *time.Time `gorm:"column:started_at"`
	FinishedAt      *time.Time `gorm:"column:finished_at"`
}

func (stepModel) TableName() string { return "exec_step" }

type StepRepository struct {
	db *gorm.DB
}

func NewStepRepository(db *gorm.DB) *StepRepository {
	return &StepRepository{db: db}
}

func (r *StepRepository) Create(ctx context.Context, step *domain.Step) error {
	if r == nil || r.db == nil {
		return errors.New("execution step repository is not configured")
	}
	if step == nil {
		return errors.New("step is nil")
	}
	if err := r.ensureParentTaskExists(ctx, step.TaskID); err != nil {
		return err
	}
	out, err := marshalAnyMap(step.Output)
	if err != nil {
		return err
	}
	params, err := marshalAnyMap(step.Parameters)
	if err != nil {
		return err
	}
	rollback, err := marshalAnyMap(step.RollbackPlan)
	if err != nil {
		return err
	}
	args, err := marshalAnyMap(step.Arguments)
	if err != nil {
		return err
	}
	redaction, err := marshalAnyMap(step.OutputRedaction)
	if err != nil {
		return err
	}
	phase := string(step.Phase)
	if phase == "" {
		phase = string(domain.StepPhaseForward)
	}
	deps, err := marshalStringSlice(step.DependsOn)
	if err != nil {
		return err
	}
	condition, err := marshalAnyMap(step.Condition)
	if err != nil {
		return err
	}
	m := stepModel{
		StepID:          step.ID,
		TaskID:          step.TaskID,
		StepOrder:       step.StepOrder,
		Name:            step.Name,
		ActionType:      step.ActionType,
		Status:          string(step.Status),
		Phase:           phase,
		RunbookStepID:   step.RunbookStepID,
		CommandSpecID:   step.CommandSpecID,
		CommandTemplate: step.CommandTemplate,
		MediumID:        step.MediumID,
		DependsOn:       deps,
		ContinueOnFail:  step.ContinueOnFail,
		Attempt:         step.EffectiveAttempt(),
		ConditionExpr:   condition,
		Arguments:       args,
		OutputRedaction: redaction,
		WorkingDir:      step.WorkingDir,
		RequiresTTY:     step.RequiresTTY,
		Parameters:      params,
		RiskLevel:       string(step.RiskLevel),
		DryRun:          step.DryRun,
		RollbackPlan:    rollback,
		TimeoutSeconds:  step.TimeoutSeconds,
		Output:          out,
		ErrorMessage:    step.ErrorMessage,
		StartedAt:       step.StartedAt,
		FinishedAt:      step.FinishedAt,
	}
	if err := r.db.WithContext(ctx).Create(&m).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
	}
	step.CreatedAt = m.CreatedAt
	step.UpdatedAt = m.UpdatedAt
	return nil
}

func (r *StepRepository) Update(ctx context.Context, step *domain.Step) error {
	if r == nil || r.db == nil {
		return errors.New("execution step repository is not configured")
	}
	if step == nil {
		return errors.New("step is nil")
	}
	out, err := marshalAnyMap(step.Output)
	if err != nil {
		return err
	}
	// map 更新而非 struct 更新（批次 L5b 修复）：本方法是执行结果部分落账——
	// GORM struct Updates 跳过零值字段，error_message 清空与 started_at/finished_at
	// 归 nil（批次 L5d 步骤重试复位的必需语义）在 struct 模式下静默不入 SET 子句。
	// map 键全量入 SET，零值语义可持久化；updated_at 由 GORM AutoUpdateTime 约定自动追加。
	// attempt 随结果落账原样写回（批次 L5d）：落账方持有的是调度时刻加载的步骤快照，
	// 轮次只由重试事务（ResetStepAndTransition）推进，这里写回同值，不会回退。
	res := r.db.WithContext(ctx).Model(&stepModel{}).Where("step_id = ?", step.ID).Updates(map[string]any{
		"status":        string(step.Status),
		"output":        out,
		"error_message": step.ErrorMessage,
		"started_at":    step.StartedAt,
		"finished_at":   step.FinishedAt,
		"attempt":       step.EffectiveAttempt(),
	})
	if res.Error != nil {
		return database.MapUniqueViolation(res.Error, domain.ErrAlreadyExists)
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// MarkRunningCAS 步骤级 compare-and-swap 派单命门（批次 13 并行调度安全）：
// 仅当步骤仍 pending 才置 running——两个 agent/worker 竞拾同一步骤时行数判定
// 仅一者胜，败者放弃派发。这是并行分支下去重的唯一正确性边界
// （任务级 dispatch_status 门控在并行语义下既不足也不必要，批次 13 不再承担此责）。
func (r *StepRepository) MarkRunningCAS(ctx context.Context, stepID string, startedAt time.Time) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("execution step repository is not configured")
	}
	res := r.db.WithContext(ctx).Model(&stepModel{}).
		Where("step_id = ? AND status = ?", strings.TrimSpace(stepID), string(domain.StepPending)).
		Updates(map[string]any{
			"status":     string(domain.StepRunning),
			"started_at": startedAt,
			"updated_at": startedAt,
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// MarkRunningWithCap 带并发上限的认领（批次 L5f）：在 MarkRunningCAS 之上额外要求
// 本任务本相位 running 步骤数 < maxParallel，且"计数+置位"对并发认领方原子——
// 事务内先对任务行 SELECT ... FOR UPDATE 串行化同任务的所有认领方（跨 agent/worker/进程），
// 再计数、CAS。maxParallel<=0 退化为无上限 MarkRunningCAS。
// 返回 false 同时覆盖"步骤已被他人认领"与"并发度已满"，调用方一律视为认领落败。
func (r *StepRepository) MarkRunningWithCap(
	ctx context.Context, taskID string, phase domain.StepPhase, stepID string,
	startedAt time.Time, maxParallel int,
) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("execution step repository is not configured")
	}
	if maxParallel <= 0 {
		return r.MarkRunningCAS(ctx, stepID, startedAt)
	}
	if phase == "" {
		phase = domain.StepPhaseForward
	}
	claimed := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var lock taskModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").
			Where("task_id = ?", strings.TrimSpace(taskID)).First(&lock).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return domain.ErrNotFound
			}
			return err
		}
		var running int64
		if err := tx.Model(&stepModel{}).
			Where("task_id = ? AND phase = ? AND status = ?", strings.TrimSpace(taskID), string(phase), string(domain.StepRunning)).
			Count(&running).Error; err != nil {
			return err
		}
		if running >= int64(maxParallel) {
			return nil
		}
		res := tx.Model(&stepModel{}).
			Where("step_id = ? AND status = ?", strings.TrimSpace(stepID), string(domain.StepPending)).
			Updates(map[string]any{
				"status":     string(domain.StepRunning),
				"started_at": startedAt,
				"updated_at": startedAt,
			})
		if res.Error != nil {
			return res.Error
		}
		claimed = res.RowsAffected == 1
		return nil
	})
	if err != nil {
		return false, err
	}
	return claimed, nil
}

func (r *StepRepository) ListByTaskID(ctx context.Context, taskID string) ([]domain.Step, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("execution step repository is not configured")
	}
	var rows []stepModel
	if err := r.db.WithContext(ctx).
		Where("task_id = ?", strings.TrimSpace(taskID)).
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

func (r *StepRepository) ensureParentTaskExists(ctx context.Context, taskID string) error {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return domain.ErrInvalidArgument
	}
	var count int64
	if err := r.db.WithContext(ctx).Model(&taskModel{}).Where("task_id = ?", taskID).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func toStepDomain(m *stepModel) domain.Step {
	return domain.Step{
		ID:              m.StepID,
		TaskID:          m.TaskID,
		StepOrder:       m.StepOrder,
		Name:            m.Name,
		ActionType:      m.ActionType,
		Status:          domain.StepStatus(m.Status),
		Phase:           domain.StepPhase(m.Phase),
		RunbookStepID:   m.RunbookStepID,
		CommandSpecID:   m.CommandSpecID,
		CommandTemplate: m.CommandTemplate,
		MediumID:        m.MediumID,
		DependsOn:       unmarshalStringSlice(m.DependsOn),
		ContinueOnFail:  m.ContinueOnFail,
		Attempt:         m.Attempt,
		Condition:       unmarshalAnyMap(m.ConditionExpr),
		Arguments:       unmarshalAnyMap(m.Arguments),
		OutputRedaction: unmarshalAnyMap(m.OutputRedaction),
		WorkingDir:      m.WorkingDir,
		RequiresTTY:     m.RequiresTTY,
		Parameters:      unmarshalAnyMap(m.Parameters),
		RiskLevel:       domain.RiskLevel(m.RiskLevel),
		DryRun:          m.DryRun,
		RollbackPlan:    unmarshalAnyMap(m.RollbackPlan),
		TimeoutSeconds:  m.TimeoutSeconds,
		Output:          unmarshalAnyMap(m.Output),
		ErrorMessage:    m.ErrorMessage,
		StartedAt:       m.StartedAt,
		FinishedAt:      m.FinishedAt,
		CreatedAt:       m.CreatedAt,
		UpdatedAt:       m.UpdatedAt,
	}
}
