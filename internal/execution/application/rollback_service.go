package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
)

// 批次 8 自动回滚编排（步骤级逆序、纯手动触发+CONFIRM、扩任务状态机，决策见
// ops/execution-contract.md §4.1）。语义要点：
//   - 仅 agent 模式且 failed 任务可发起；正向 success 步骤按 step_order 逆序物化回滚步骤；
//   - 步骤 rollback_plan 含 command_spec_id 为可执行，纯 description 建议性文本不参与自动执行；
//   - 回滚参数为 rollback_plan.parameters 字面 JSON，按 spec argument_schema 校验并预渲染，
//     不引用正向步骤输出/参数（v1 边界如实登记）；
//   - 任一步骤 spec 缺失/禁用/校验失败即整体拒绝发起（fail-closed）——修复后可放弃重发；
//   - 放弃回滚事务删除从未执行的 pending 回滚步骤（无执行证据，审计行保留全轨迹）。

// RollbackStepPreview 回滚覆盖预览（发起响应与前端确认 modal 数据源）。
type RollbackStepPreview struct {
	StepID      string `json:"step_id"`
	Name        string `json:"name"`
	StepOrder   int    `json:"step_order"`
	Executable  bool   `json:"executable"`
	Description string `json:"description,omitempty"`
}

// RollbackInitiation 发起回滚结果：任务 DTO + 覆盖清单（executable/advisory）。
type RollbackInitiation struct {
	Task           TaskDTO               `json:"task"`
	ExecutableStep []RollbackStepPreview `json:"executable_steps"`
	AdvisoryStep   []RollbackStepPreview `json:"advisory_steps"`
}

// rollbackTransactor 解析事务端口；未装配返回 nil false（降级 Unavailable）。
func (s *TaskService) rollbackTransactor() (domain.RollbackTransactor, bool) {
	if s == nil || s.tasks == nil {
		return nil, false
	}
	tx, ok := s.tasks.(domain.RollbackTransactor)
	return tx, ok
}

// InitiateRollback 发起回滚：failed → rollback_pending，事务物化逆序回滚步骤。
func (s *TaskService) InitiateRollback(ctx context.Context, taskID string, actor Actor) (*RollbackInitiation, error) {
	if s == nil || s.tasks == nil || s.steps == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "execution service is not enabled")
	}
	tx, ok := s.rollbackTransactor()
	if !ok {
		return nil, apperr.New(apperr.CodeUnavailable, "rollback orchestration is not configured")
	}
	taskID = strings.TrimSpace(taskID)
	task, err := s.tasks.GetByID(ctx, taskID)
	if err != nil {
		return nil, wrapExecError(err, "load execution task failed")
	}
	// 批次 G2：写动作对象级收窄——与详情同一谓词（存在性已由上方装载保证）。
	if err := s.checkDetailScope(ctx, taskID, actor.UserID); err != nil {
		return nil, err
	}
	if !domain.CanRollbackInitiate(task.Status) {
		return nil, apperr.New(apperr.CodeFailedPrecondition, fmt.Sprintf(
			"task status %q cannot initiate rollback (only failed)", task.Status))
	}
	if task.ExecutionMode != domain.ModeAgent && task.ExecutionMode != domain.ModeAdapter {
		return nil, apperr.New(apperr.CodeFailedPrecondition,
			"only agent/adapter-mode tasks support rollback orchestration")
	}
	steps, err := s.steps.ListByTaskID(ctx, taskID)
	if err != nil {
		return nil, wrapExecError(err, "list execution steps failed")
	}
	// 已成功 forward 步骤逆序（step_order 降序）——撤销最后完成的动作优先。
	succeeded := make([]domain.Step, 0, len(steps))
	maxOrder := 0
	for _, st := range steps {
		if st.StepOrder > maxOrder {
			maxOrder = st.StepOrder
		}
		phase := st.Phase
		if phase == "" {
			phase = domain.StepPhaseForward
		}
		if phase == domain.StepPhaseForward && st.Status == domain.StepSuccess {
			succeeded = append(succeeded, st)
		}
	}
	if len(succeeded) == 0 {
		return nil, apperr.New(apperr.CodeFailedPrecondition,
			"no succeeded forward steps to roll back")
	}
	// 批次 13：回滚顺序改逆拓扑推导——step_order 降序在一般 DAG 下不保证
	// "先撤销依赖者"（模板不强制依赖序低于被依赖序）。成功集依赖闭包
	// （步骤成功蕴含其全部传递依赖成功），子集内逆拓扑即正确撤销序。
	rollbackOrder, err := domain.ReverseTopoOrder(succeeded)
	if err != nil {
		return nil, wrapExecError(err, "derive rollback order failed")
	}
	succeededByID := map[string]domain.Step{}
	for _, st := range succeeded {
		succeededByID[st.ID] = st
	}

	now := s.now()
	executable := make([]RollbackStepPreview, 0, len(succeeded))
	advisory := make([]RollbackStepPreview, 0)
	materialized := make([]domain.Step, 0, len(succeeded))
	for _, stID := range rollbackOrder {
		st := succeededByID[stID]
		specID, _ := st.RollbackPlan["command_spec_id"].(string)
		specID = strings.TrimSpace(specID)
		desc, _ := st.RollbackPlan["description"].(string)
		if specID == "" {
			advisory = append(advisory, RollbackStepPreview{
				StepID: st.ID, Name: st.Name, StepOrder: st.StepOrder, Executable: false,
				Description: firstNonEmpty(strings.TrimSpace(desc), "rollback_plan 无 command_spec_id，仅建议性文本"),
			})
			continue
		}
		spec, loadErr := loadEnabledCommandSpec(ctx, s.specs, specID)
		if loadErr != nil {
			return nil, wrapExecError(loadErr, fmt.Sprintf(
				"step %d (%s) rollback command spec invalid; fix the spec or template then retry", st.StepOrder, st.Name))
		}
		// 批次 13：回滚步骤继承源正向步骤的介体（跨介体 DAG 下任务级介体
		// 仅是首步展示值，校验必须以实际执行介体为准）。
		if stepMedium := s.loadStepMedium(ctx, st); stepMedium != nil {
			if err := mediumSupportsSpec(stepMedium, spec); err != nil {
				return nil, apperr.Newf(apperr.CodeOf(err),
					"step %d (%s) rollback command spec %s is not supported by step medium: %s",
					st.StepOrder, st.Name, specID, apperr.MessageOf(err))
			}
		}
		arguments := rollbackArguments(st.RollbackPlan)
		if err := ValidateCommandArguments(spec.ArgumentSchema, arguments); err != nil {
			return nil, wrapExecError(err, fmt.Sprintf("step %d (%s) rollback arguments invalid", st.StepOrder, st.Name))
		}
		if _, err := BuildCommandArgv(spec.CommandTemplate, arguments); err != nil {
			return nil, wrapExecError(err, fmt.Sprintf("step %d (%s) rollback command render failed", st.StepOrder, st.Name))
		}
		stepMediumID := strings.TrimSpace(st.MediumID)
		dependsOn := []string{}
		if len(materialized) > 0 {
			// 批次 13：回滚链串行化物化——每步依赖前一回滚步（v1 保守串行，
			// 逆拓扑顺序保证"先撤销依赖者"的正确性；并行回滚为后续候选）。
			dependsOn = []string{materialized[len(materialized)-1].ID}
		}
		materialized = append(materialized, domain.Step{
			ID:              "step-" + uuid.NewString(),
			TaskID:          taskID,
			StepOrder:       maxOrder + len(materialized) + 1,
			Name:            fmt.Sprintf("回滚: %s", st.Name),
			ActionType:      "command",
			Status:          domain.StepPending,
			Phase:           domain.StepPhaseRollback,
			MediumID:        stepMediumID,
			DependsOn:       dependsOn,
			CommandSpecID:   spec.CommandSpecID,
			CommandTemplate: spec.CommandTemplate,
			Arguments:       cloneMap(arguments),
			OutputRedaction: cloneMap(spec.OutputRedaction),
			Parameters:      cloneMap(arguments),
			RiskLevel:       spec.RiskLevel,
			RollbackPlan:    map[string]any{"rollback_for_step_id": st.ID, "rollback_for_step_order": st.StepOrder},
			TimeoutSeconds:  spec.TimeoutSeconds,
		})
		executable = append(executable, RollbackStepPreview{
			StepID: st.ID, Name: st.Name, StepOrder: st.StepOrder, Executable: true,
			Description: strings.TrimSpace(desc),
		})
	}
	if len(materialized) == 0 {
		return nil, apperr.New(apperr.CodeFailedPrecondition,
			"no succeeded step carries an executable rollback command (rollback_plan.command_spec_id); rollback plan is advisory only")
	}

	updated, err := tx.CreateStepsAndTransition(ctx, taskID, materialized,
		domain.StatusFailed, domain.StatusRollbackPending, func(t *domain.Task) {
			t.UpdatedAt = now
		})
	if err != nil {
		return nil, wrapExecError(err, "initiate rollback failed")
	}
	s.recordAudit(ctx, taskID, actor.UserID, AuditRollbackInitiate, map[string]any{
		"executable_steps": len(executable), "advisory_steps": len(advisory),
	})
	return &RollbackInitiation{
		Task:           ToTaskDTO(*updated),
		ExecutableStep: executable,
		AdvisoryStep:   advisory,
	}, nil
}

// ConfirmRollback 确认回滚：rollback_pending → rollback_running，CONFIRM 文本强校验。
func (s *TaskService) ConfirmRollback(ctx context.Context, taskID string, actor Actor, confirmText string) (*TaskDTO, error) {
	if s == nil || s.tasks == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "execution service is not enabled")
	}
	if strings.TrimSpace(confirmText) != confirmTextRequired {
		return nil, apperr.New(apperr.CodeInvalidArgument, "confirm_text must be CONFIRM")
	}
	// 批次 G2：写动作对象级收窄——与详情同一谓词，404 先于 403。
	if err := s.checkWriteScope(ctx, taskID, actor.UserID); err != nil {
		return nil, err
	}
	now := s.now()
	task, err := s.tasks.UpdateStatusIf(ctx, strings.TrimSpace(taskID),
		domain.StatusRollbackPending, domain.StatusRollbackRunning, func(t *domain.Task) {
			t.DispatchStatus = domain.DispatchPending
			t.UpdatedAt = now
		})
	if err != nil {
		return nil, wrapExecError(err, "confirm rollback failed")
	}
	s.recordAudit(ctx, task.ID, actor.UserID, AuditRollbackConfirm, map[string]any{"status": string(domain.StatusRollbackRunning)})
	dto := ToTaskDTO(*task)
	return &dto, nil
}

// CancelRollback 放弃回滚：rollback_pending → failed，事务删除 pending 回滚步骤。
// 步骤从未执行（rollback_pending 相位不可调度），无执行证据损失；放弃后可重新发起。
func (s *TaskService) CancelRollback(ctx context.Context, taskID string, actor Actor) (*TaskDTO, error) {
	if s == nil || s.tasks == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "execution service is not enabled")
	}
	tx, ok := s.rollbackTransactor()
	if !ok {
		return nil, apperr.New(apperr.CodeUnavailable, "rollback orchestration is not configured")
	}
	// 批次 G2：写动作对象级收窄——与详情同一谓词，404 先于 403。
	if err := s.checkWriteScope(ctx, taskID, actor.UserID); err != nil {
		return nil, err
	}
	now := s.now()
	task, err := tx.DeletePendingStepsAndTransition(ctx, strings.TrimSpace(taskID), domain.StepPhaseRollback,
		domain.StatusRollbackPending, domain.StatusFailed, func(t *domain.Task) {
			t.UpdatedAt = now
		})
	if err != nil {
		return nil, wrapExecError(err, "cancel rollback failed")
	}
	s.recordAudit(ctx, task.ID, actor.UserID, AuditRollbackCancel, map[string]any{"status": string(domain.StatusFailed)})
	dto := ToTaskDTO(*task)
	return &dto, nil
}

// loadTaskMedium 加载任务介体（回滚 spec 介质适配校验用）；介体缺失降级 nil 不阻塞。
// loadStepMedium 步骤介体解析（批次 13）：步骤 medium_id 优先；
// 空值（批次 13 前历史行或异常数据）回退 nil——校验跳过、物化继承空值，
// 调度侧空介体步骤永不被认领（fail-closed 方向）。
func (s *TaskService) loadStepMedium(ctx context.Context, st domain.Step) *domain.ExecutionMedium {
	if s.media == nil || strings.TrimSpace(st.MediumID) == "" {
		return nil
	}
	medium, err := s.media.GetByID(ctx, strings.TrimSpace(st.MediumID))
	if err != nil {
		return nil
	}
	return medium
}

func (s *TaskService) loadTaskMedium(ctx context.Context, task *domain.Task) (*domain.ExecutionMedium, error) {
	if s.media == nil || task == nil || strings.TrimSpace(task.MediumID) == "" {
		return nil, nil
	}
	medium, err := s.media.GetByID(ctx, strings.TrimSpace(task.MediumID))
	if err != nil {
		return nil, err
	}
	return medium, nil
}

// rollbackArguments 提取 rollback_plan.parameters 字面参数（v1 不引用正向步骤输出）。
func rollbackArguments(plan map[string]any) map[string]any {
	out := map[string]any{}
	if plan == nil {
		return out
	}
	raw, ok := plan["parameters"].(map[string]any)
	if !ok {
		return out
	}
	for k, v := range raw {
		out[k] = v
	}
	return out
}

func firstNonEmpty(v, fallback string) string {
	if v != "" {
		return v
	}
	return fallback
}
