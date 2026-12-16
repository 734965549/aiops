package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

type taskModel struct {
	database.BaseModel
	TaskID            string     `gorm:"column:task_id;type:varchar(36);uniqueIndex;not null"`
	Name              string     `gorm:"column:name;type:varchar(255);not null"`
	SourceType        string     `gorm:"column:source_type;type:varchar(32);not null;index:idx_exec_task_source,priority:1"`
	SourceID          string     `gorm:"column:source_id;type:varchar(128);not null;default:'';index:idx_exec_task_source,priority:2"`
	OperationType     string     `gorm:"column:operation_type;type:varchar(32);not null"`
	TargetType        string     `gorm:"column:target_type;type:varchar(64);not null;default:''"`
	TargetID          string     `gorm:"column:target_id;type:varchar(128);not null;default:''"`
	TargetName        string     `gorm:"column:target_name;type:varchar(255);not null;default:''"`
	Environment       string     `gorm:"column:environment;type:varchar(64);not null;default:''"`
	RiskLevel         string     `gorm:"column:risk_level;type:varchar(16);not null"`
	Status            string     `gorm:"column:status;type:varchar(32);not null;index:idx_exec_task_status_created,priority:1"`
	Parameters        []byte     `gorm:"column:parameters;type:jsonb;not null;default:'{}'::jsonb"`
	RollbackPlan      []byte     `gorm:"column:rollback_plan;type:jsonb;not null;default:'{}'::jsonb"`
	RunbookTemplateID string     `gorm:"column:runbook_template_id;type:varchar(36);not null;default:''"`
	RunbookSnapshot   []byte     `gorm:"column:runbook_snapshot;type:jsonb;not null;default:'{}'::jsonb"`
	DryRun            bool       `gorm:"column:dry_run;not null;default:false"`
	ExecutionMode     string     `gorm:"column:execution_mode;type:varchar(16);not null;default:'simulated'"`
	MediumID          string     `gorm:"column:medium_id;type:varchar(64);not null;default:''"`
	AgentID           string     `gorm:"column:agent_id;type:varchar(64);not null;default:''"`
	DispatchStatus    string     `gorm:"column:dispatch_status;type:varchar(32);not null;default:''"`
	LeaseID           string     `gorm:"column:lease_id;type:varchar(64);not null;default:''"`
	CommandSpecID     string     `gorm:"column:command_spec_id;type:varchar(64);not null;default:''"`
	ResultSummary     string     `gorm:"column:result_summary;type:varchar(512);not null;default:''"`
	ErrorMessage      string     `gorm:"column:error_message;type:text;not null;default:''"`
	ApprovalID        string     `gorm:"column:approval_id;type:varchar(36);not null;default:''"`
	MaxParallel       int        `gorm:"column:max_parallel;not null;default:0"`
	CreatedBy         string     `gorm:"column:created_by;type:varchar(36);not null;default:''"`
	ConfirmedBy       string     `gorm:"column:confirmed_by;type:varchar(36);not null;default:''"`
	ExecutedBy        string     `gorm:"column:executed_by;type:varchar(36);not null;default:''"`
	ConfirmedAt       *time.Time `gorm:"column:confirmed_at"`
	StartedAt         *time.Time `gorm:"column:started_at"`
	FinishedAt        *time.Time `gorm:"column:finished_at"`
}

func (taskModel) TableName() string { return "exec_task" }

type TaskRepository struct {
	db *gorm.DB
}

func NewTaskRepository(db *gorm.DB) *TaskRepository {
	return &TaskRepository{db: db}
}

func (r *TaskRepository) CreateWithSteps(ctx context.Context, task *domain.Task, steps []domain.Step) error {
	if r == nil || r.db == nil {
		return errors.New("execution task repository is not configured")
	}
	if task == nil {
		return errors.New("task is nil")
	}
	if err := domain.ValidateStepsForTask(task, steps); err != nil {
		return err
	}
	// TxOrDB（W1c）：编排方（如 inspection 建议转执行）经 ctx 传入事务时
	// 加入其中——嵌套 Transaction 退化为 SAVEPOINT；无 tx 时行为不变。
	return database.TxOrDB(ctx, r.db).WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		taskRepo := &TaskRepository{db: tx}
		stepRepo := &StepRepository{db: tx}
		if err := taskRepo.Create(ctx, task); err != nil {
			return err
		}
		for i := range steps {
			if err := stepRepo.Create(ctx, &steps[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

func (r *TaskRepository) Create(ctx context.Context, task *domain.Task) error {
	if r == nil || r.db == nil {
		return errors.New("execution task repository is not configured")
	}
	if task == nil {
		return errors.New("task is nil")
	}
	m, err := toTaskModel(task)
	if err != nil {
		return err
	}
	if err := r.db.WithContext(ctx).Create(m).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrAlreadyExists)
	}
	fillTaskFromModel(task, m)
	return nil
}

func (r *TaskRepository) Update(ctx context.Context, task *domain.Task) error {
	if r == nil || r.db == nil {
		return errors.New("execution task repository is not configured")
	}
	if task == nil {
		return errors.New("task is nil")
	}
	m, err := toTaskModel(task)
	if err != nil {
		return err
	}
	// map 更新而非 struct 更新（批次 L5b 修复）：GORM struct Updates 跳过零值字段——
	// error_message 清空、finished_at/confirmed_at 归 nil、agent_id/lease_id 清空
	// 此前全部静默不入 SET 子句（重试复活等语义在真实 PG 上不可能正确），
	// updated_at 自动刷新使 RowsAffected=1 造成成功假象。map 键全量入 SET；
	// updated_at 由 GORM AutoUpdateTime 约定自动追加。
	res := r.db.WithContext(ctx).Model(&taskModel{}).Where("task_id = ?", task.ID).Updates(map[string]any{
		"name":                m.Name,
		"source_type":         m.SourceType,
		"source_id":           m.SourceID,
		"operation_type":      m.OperationType,
		"target_type":         m.TargetType,
		"target_id":           m.TargetID,
		"target_name":         m.TargetName,
		"environment":         m.Environment,
		"risk_level":          m.RiskLevel,
		"status":              m.Status,
		"parameters":          m.Parameters,
		"rollback_plan":       m.RollbackPlan,
		"runbook_template_id": m.RunbookTemplateID,
		"runbook_snapshot":    m.RunbookSnapshot,
		"dry_run":             m.DryRun,
		"execution_mode":      m.ExecutionMode,
		"medium_id":           m.MediumID,
		"agent_id":            m.AgentID,
		"dispatch_status":     m.DispatchStatus,
		"lease_id":            m.LeaseID,
		"command_spec_id":     m.CommandSpecID,
		"result_summary":      m.ResultSummary,
		"error_message":       m.ErrorMessage,
		"approval_id":         m.ApprovalID,
		"created_by":          m.CreatedBy,
		"confirmed_by":        m.ConfirmedBy,
		"executed_by":         m.ExecutedBy,
		"confirmed_at":        m.ConfirmedAt,
		"started_at":          m.StartedAt,
		"finished_at":         m.FinishedAt,
	})
	if res.Error != nil {
		return database.MapUniqueViolation(res.Error, domain.ErrAlreadyExists)
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *TaskRepository) UpdateStatusIf(
	ctx context.Context,
	taskID string,
	fromStatus, toStatus domain.TaskStatus,
	mutator func(*domain.Task),
) (*domain.Task, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("execution task repository is not configured")
	}
	taskID = strings.TrimSpace(taskID)
	task, err := r.GetByID(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if task.Status != fromStatus {
		return nil, domain.ErrInvalidTransition
	}

	next := *task
	if mutator != nil {
		mutator(&next)
	}
	next.Status = toStatus
	if next.UpdatedAt.IsZero() {
		next.UpdatedAt = time.Now()
	}

	updates := map[string]any{
		"status":     string(toStatus),
		"updated_at": next.UpdatedAt,
	}
	if next.ExecutedBy != task.ExecutedBy {
		updates["executed_by"] = next.ExecutedBy
	}
	if next.ConfirmedBy != task.ConfirmedBy {
		updates["confirmed_by"] = next.ConfirmedBy
	}
	if next.StartedAt != task.StartedAt {
		updates["started_at"] = next.StartedAt
	}
	if next.ConfirmedAt != task.ConfirmedAt {
		updates["confirmed_at"] = next.ConfirmedAt
	}
	if next.DispatchStatus != task.DispatchStatus {
		updates["dispatch_status"] = string(next.DispatchStatus)
	}
	if next.AgentID != task.AgentID {
		updates["agent_id"] = next.AgentID
	}
	if next.LeaseID != task.LeaseID {
		updates["lease_id"] = next.LeaseID
	}
	if next.MediumID != task.MediumID {
		updates["medium_id"] = next.MediumID
	}
	// 批次 L5c：审批回推取消语义需要 finished_at/error_message 持久化——
	// diff 键缺失时 mutator 写入静默丢失（fake 仓储全量持久化会掩盖该缺口）。
	if next.FinishedAt != task.FinishedAt {
		updates["finished_at"] = next.FinishedAt
	}
	if next.ErrorMessage != task.ErrorMessage {
		updates["error_message"] = next.ErrorMessage
	}
	// 批次 L5d：重试复活（failed→running）需清空上一轮的任务摘要，同属 diff 键缺口。
	if next.ResultSummary != task.ResultSummary {
		updates["result_summary"] = next.ResultSummary
	}

	res := r.db.WithContext(ctx).Model(&taskModel{}).
		Where("task_id = ? AND status = ?", taskID, string(fromStatus)).
		Updates(updates)
	if res.Error != nil {
		return nil, database.MapUniqueViolation(res.Error, domain.ErrAlreadyExists)
	}
	if res.RowsAffected == 0 {
		return nil, domain.ErrInvalidTransition
	}
	return r.GetByID(ctx, taskID)
}

// CreateStepsAndTransition 事务内追加步骤并 CAS 流转任务状态（批次 8 回滚物化）。
// 步骤插入与状态流转同生共死：CAS 失败（并发发起/状态已变）时步骤插入回滚，
// 不留孤儿 rollback 步骤；uq_exec_step_task_order 唯一约束兜底重复物化。
func (r *TaskRepository) CreateStepsAndTransition(
	ctx context.Context,
	taskID string,
	steps []domain.Step,
	fromStatus, toStatus domain.TaskStatus,
	mutator func(*domain.Task),
) (*domain.Task, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("execution task repository is not configured")
	}
	if len(steps) == 0 {
		return nil, domain.ErrInvalidArgument
	}
	var result *domain.Task
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		taskRepo := &TaskRepository{db: tx}
		stepRepo := &StepRepository{db: tx}
		for i := range steps {
			if err := stepRepo.Create(ctx, &steps[i]); err != nil {
				return err
			}
		}
		task, err := taskRepo.UpdateStatusIf(ctx, taskID, fromStatus, toStatus, mutator)
		if err != nil {
			return err
		}
		result = task
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ResetStepAndTransition 事务内复位失败步骤并 CAS 复活任务（批次 L5d 手动重试）。
// step 为已按 domain.ResetStepForRetry 复位的副本（pending、attempt+1、证据清空）。
// 步骤复位以 status='failed' 为 CAS 条件，与任务 failed→running 流转同生共死：
// 并发重试/步骤已被他人复位时 RowsAffected=0 → ErrInvalidTransition 整体回滚，
// 不出现"任务已复活但步骤未复位"（任务永远无活可干）或反向的撕裂窗口。
func (r *TaskRepository) ResetStepAndTransition(
	ctx context.Context,
	taskID string,
	step domain.Step,
	fromStatus, toStatus domain.TaskStatus,
	mutator func(*domain.Task),
) (*domain.Task, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("execution task repository is not configured")
	}
	out, err := marshalAnyMap(step.Output)
	if err != nil {
		return nil, err
	}
	var result *domain.Task
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.WithContext(ctx).Model(&stepModel{}).
			Where("task_id = ? AND step_id = ? AND status = ?",
				strings.TrimSpace(taskID), strings.TrimSpace(step.ID), string(domain.StepFailed)).
			Updates(map[string]any{
				"status":        string(step.Status),
				"attempt":       step.EffectiveAttempt(),
				"output":        out,
				"error_message": step.ErrorMessage,
				"started_at":    step.StartedAt,
				"finished_at":   step.FinishedAt,
				"updated_at":    step.UpdatedAt,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return domain.ErrInvalidTransition
		}
		taskRepo := &TaskRepository{db: tx}
		task, err := taskRepo.UpdateStatusIf(ctx, taskID, fromStatus, toStatus, mutator)
		if err != nil {
			return err
		}
		result = task
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// UpdateStepMediumAndTransition 事务内更新单步骤介体并 CAS 流转任务（批次 J4 确认时介体覆盖）。
// 步骤介体是批次 13 起的派发路由事实，任务 medium_id 是展示/簿记面——
// 两者与状态流转必须原子：任一步失败整体回滚，不出现"任务已确认但步骤仍指旧介体"的背离窗口。
func (r *TaskRepository) UpdateStepMediumAndTransition(
	ctx context.Context,
	taskID, stepID, mediumID string,
	fromStatus, toStatus domain.TaskStatus,
	mutator func(*domain.Task),
) (*domain.Task, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("execution task repository is not configured")
	}
	var result *domain.Task
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.WithContext(ctx).Model(&stepModel{}).
			Where("task_id = ? AND step_id = ?", strings.TrimSpace(taskID), strings.TrimSpace(stepID)).
			Updates(map[string]any{"medium_id": strings.TrimSpace(mediumID), "updated_at": time.Now()})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return domain.ErrNotFound
		}
		taskRepo := &TaskRepository{db: tx}
		task, err := taskRepo.UpdateStatusIf(ctx, taskID, fromStatus, toStatus, mutator)
		if err != nil {
			return err
		}
		result = task
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// DeletePendingStepsAndTransition 事务内删除指定相位 pending 步骤并 CAS 流转（批次 8 放弃回滚）。
// 仅删除从未执行的 pending 步骤——无输出/日志等执行证据，审计行已记录发起与放弃动作，
// 不损审计诚实性；已运行步骤永不匹配删除条件。
func (r *TaskRepository) DeletePendingStepsAndTransition(
	ctx context.Context,
	taskID string,
	phase domain.StepPhase,
	fromStatus, toStatus domain.TaskStatus,
	mutator func(*domain.Task),
) (*domain.Task, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("execution task repository is not configured")
	}
	var result *domain.Task
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.WithContext(ctx).
			Where("task_id = ? AND phase = ? AND status = ?", strings.TrimSpace(taskID), string(phase), string(domain.StepPending)).
			Delete(&stepModel{}).Error; err != nil {
			return err
		}
		taskRepo := &TaskRepository{db: tx}
		task, err := taskRepo.UpdateStatusIf(ctx, taskID, fromStatus, toStatus, mutator)
		if err != nil {
			return err
		}
		result = task
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (r *TaskRepository) GetByID(ctx context.Context, taskID string) (*domain.Task, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("execution task repository is not configured")
	}
	var m taskModel
	if err := r.db.WithContext(ctx).Where("task_id = ?", strings.TrimSpace(taskID)).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	t := toTaskDomain(&m)
	return &t, nil
}

func (r *TaskRepository) List(ctx context.Context, filter domain.TaskFilter) ([]domain.Task, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("execution task repository is not configured")
	}
	q := r.applyFilter(r.db.WithContext(ctx).Model(&taskModel{}), filter)
	var rows []taskModel
	if err := q.Order("created_at DESC, id DESC").Limit(filter.Limit).Offset(filter.Offset).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Task, 0, len(rows))
	for _, row := range rows {
		out = append(out, toTaskDomain(&row))
	}
	return out, nil
}

func (r *TaskRepository) Count(ctx context.Context, filter domain.TaskFilter) (int64, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("execution task repository is not configured")
	}
	var total int64
	q := r.applyFilter(r.db.WithContext(ctx).Model(&taskModel{}), filter)
	if err := q.Count(&total).Error; err != nil {
		return 0, err
	}
	return total, nil
}

func (r *TaskRepository) applyFilter(q *gorm.DB, filter domain.TaskFilter) *gorm.DB {
	if len(filter.Statuses) > 0 {
		statuses := make([]string, 0, len(filter.Statuses))
		for _, s := range filter.Statuses {
			statuses = append(statuses, string(s))
		}
		q = q.Where("status IN ?", statuses)
	}
	if filter.SourceType != "" {
		q = q.Where("source_type = ?", filter.SourceType)
	}
	if filter.Environment != "" {
		q = q.Where("environment = ?", filter.Environment)
	}
	if filter.SourceID != "" {
		q = q.Where("source_id = ?", filter.SourceID)
	}
	if filter.Keyword != "" {
		kw := "%" + filter.Keyword + "%"
		q = q.Where("name ILIKE ? OR target_name ILIKE ?", kw, kw)
	}
	if filter.ScopeCreator != "" {
		q = applyTaskScopePredicate(q, filter.ScopeCreator, filter.ScopeOwnerTeams)
	}
	return q
}

// applyTaskScopePredicate 数据范围谓词（批次 Z4b，批次 G3 调整；列表/计数/详情判定共用）：
// 可见 = source_type<>'alert'（非告警来源全员可见，批次 G3 决策——手动/AI 会话/巡检来源
// 任务无告警归属载体，跨人协作面不收窄）
//
//	OR 本人创建
//	OR（source_type='alert' 且告警在 owner_team 派生链内）。
//
// 告警派生链与 alert 模块完全同构（labels.account_id 直连 + asset_resource 兜底）；
// ownerTeams 为空时告警腿不成立，只剩非告警腿与创建者腿。
func applyTaskScopePredicate(q *gorm.DB, creator string, ownerTeams []string) *gorm.DB {
	if len(ownerTeams) == 0 {
		return q.Where("source_type <> 'alert' OR created_by = ?", creator)
	}
	accountScope := "SELECT account_id FROM integration_account WHERE owner_team IN ?"
	alertScope := "SELECT alert_id FROM alert_alert WHERE labels->>'account_id' IN (" + accountScope + ") OR resource_id IN (SELECT resource_id FROM asset_resource WHERE integration_account_id IN (" + accountScope + "))"
	return q.Where(
		"source_type <> 'alert' OR created_by = ? OR (source_type = 'alert' AND source_id IN ("+alertScope+"))",
		creator, ownerTeams, ownerTeams,
	)
}

// VisibleForUser 详情对象级判定：与列表过滤同一谓词。
func (r *TaskRepository) VisibleForUser(ctx context.Context, taskID, userID string, ownerTeams []string) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("execution task repository is not configured")
	}
	if userID == "" {
		return false, nil
	}
	var count int64
	q := r.db.WithContext(ctx).Model(&taskModel{}).Where("task_id = ?", strings.TrimSpace(taskID))
	q = applyTaskScopePredicate(q, userID, ownerTeams)
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// FindTasksWithStepsOnMedium 步骤驱动的任务发现（批次 13 DAG 并行化）。
// stepStatus=pending 供派单发现；running 供 cloudrun 轮询段发现在途任务。
// 取代任务级 FindDispatchableTask 的三处单步骤假设：
//   - medium 匹配下沉到步骤级（跨介体任务的并行分支可被各自介体发现）；
//   - 不再过滤 dispatch_status——它原是单步骤在途的串行化令牌，
//     DAG 并行派发下步骤级 MarkRunningCAS 才是去重命门；
//   - 不再过滤 execution_mode——步骤介体即路由事实，混合任务双通道各自发现。
//
// 任务状态门保留（pending_execute/running/rollback_running 才可调度）；
// FIFO 公平性按任务创建序；limit 约束单次扫描面。
func (r *TaskRepository) FindTasksWithStepsOnMedium(ctx context.Context, mediumID string, stepStatus domain.StepStatus, limit int) ([]domain.Task, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("execution task repository is not configured")
	}
	if limit <= 0 {
		limit = 20
	}
	var rows []taskModel
	err := r.db.WithContext(ctx).
		Where("status IN ?", []string{
			string(domain.StatusPendingExecute), string(domain.StatusRunning), string(domain.StatusRollbackRunning)}).
		Where("EXISTS (SELECT 1 FROM exec_step s WHERE s.task_id = exec_task.task_id AND s.medium_id = ? AND s.status = ?)",
			strings.TrimSpace(mediumID), string(stepStatus)).
		Order("created_at ASC, id ASC").
		Limit(limit).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]domain.Task, 0, len(rows))
	for i := range rows {
		out = append(out, toTaskDomain(&rows[i]))
	}
	return out, nil
}

func toTaskModel(task *domain.Task) (*taskModel, error) {
	params, err := marshalAnyMap(task.Parameters)
	if err != nil {
		return nil, err
	}
	rollback, err := marshalAnyMap(task.RollbackPlan)
	if err != nil {
		return nil, err
	}
	snapshot, err := marshalAnyMap(task.RunbookSnapshot)
	if err != nil {
		return nil, err
	}
	return &taskModel{
		TaskID:            task.ID,
		Name:              task.Name,
		SourceType:        string(task.SourceType),
		SourceID:          task.SourceID,
		OperationType:     string(task.OperationType),
		TargetType:        task.TargetType,
		TargetID:          task.TargetID,
		TargetName:        task.TargetName,
		Environment:       task.Environment,
		RiskLevel:         string(task.RiskLevel),
		Status:            string(task.Status),
		Parameters:        params,
		RollbackPlan:      rollback,
		RunbookTemplateID: task.RunbookTemplateID,
		RunbookSnapshot:   snapshot,
		DryRun:            task.DryRun,
		ExecutionMode:     string(task.ExecutionMode),
		MediumID:          task.MediumID,
		AgentID:           task.AgentID,
		DispatchStatus:    string(task.DispatchStatus),
		LeaseID:           task.LeaseID,
		CommandSpecID:     task.CommandSpecID,
		ResultSummary:     task.ResultSummary,
		ErrorMessage:      task.ErrorMessage,
		ApprovalID:        task.ApprovalID,
		MaxParallel:       task.MaxParallel,
		CreatedBy:         task.CreatedBy,
		ConfirmedBy:       task.ConfirmedBy,
		ExecutedBy:        task.ExecutedBy,
		ConfirmedAt:       task.ConfirmedAt,
		StartedAt:         task.StartedAt,
		FinishedAt:        task.FinishedAt,
	}, nil
}

func toTaskDomain(m *taskModel) domain.Task {
	return domain.Task{
		ID:                m.TaskID,
		Name:              m.Name,
		SourceType:        domain.SourceType(m.SourceType),
		SourceID:          m.SourceID,
		OperationType:     domain.OperationType(m.OperationType),
		TargetType:        m.TargetType,
		TargetID:          m.TargetID,
		TargetName:        m.TargetName,
		Environment:       m.Environment,
		RiskLevel:         domain.RiskLevel(m.RiskLevel),
		Status:            domain.TaskStatus(m.Status),
		Parameters:        unmarshalAnyMap(m.Parameters),
		RollbackPlan:      unmarshalAnyMap(m.RollbackPlan),
		RunbookTemplateID: m.RunbookTemplateID,
		RunbookSnapshot:   unmarshalAnyMap(m.RunbookSnapshot),
		DryRun:            m.DryRun,
		ExecutionMode:     defaultExecutionMode(m.ExecutionMode),
		MediumID:          m.MediumID,
		AgentID:           m.AgentID,
		DispatchStatus:    domain.DispatchStatus(m.DispatchStatus),
		LeaseID:           m.LeaseID,
		CommandSpecID:     m.CommandSpecID,
		ResultSummary:     m.ResultSummary,
		ErrorMessage:      m.ErrorMessage,
		ApprovalID:        m.ApprovalID,
		MaxParallel:       m.MaxParallel,
		CreatedBy:         m.CreatedBy,
		ConfirmedBy:       m.ConfirmedBy,
		ExecutedBy:        m.ExecutedBy,
		ConfirmedAt:       m.ConfirmedAt,
		StartedAt:         m.StartedAt,
		FinishedAt:        m.FinishedAt,
		CreatedAt:         m.CreatedAt,
		UpdatedAt:         m.UpdatedAt,
	}
}

func fillTaskFromModel(task *domain.Task, m *taskModel) {
	task.CreatedAt = m.CreatedAt
	task.UpdatedAt = m.UpdatedAt
}

func defaultExecutionMode(raw string) domain.ExecutionMode {
	mode := domain.ExecutionMode(strings.TrimSpace(raw))
	if mode == "" {
		return domain.ModeSimulated
	}
	return mode
}
