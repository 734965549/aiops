package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 批次 J4：确认时介体覆盖（ops/execution-contract.md §5.3）。
//
// 边界：仅 execution_mode=agent、单步骤、非 Runbook 展开任务——Runbook 任务介体由
// 步骤 selector/物化步骤决定（跨介体 DAG 不适用整体改派）；确认不重估风险，
// 覆盖只改派执行位置，介体 max_risk_level 必须容纳任务既有 risk_level。

// SetMediumOverrideTransactor 装配层注入确认覆盖事务端口。
func (s *TaskService) SetMediumOverrideTransactor(tx domain.MediumOverrideTransactor) {
	if s == nil {
		return
	}
	s.mediumOverrideTx = tx
}

// validateMediumOverride 校验确认时介体覆盖的全部前置条件，返回新介体与唯一步骤。
func (s *TaskService) validateMediumOverride(ctx context.Context, task *domain.Task, mediumID string) (*domain.ExecutionMedium, *domain.Step, error) {
	if s.mediumOverrideTx == nil || s.steps == nil || s.media == nil || s.specs == nil {
		return nil, nil, apperr.New(apperr.CodeUnavailable, "medium override is not enabled")
	}
	if task.ExecutionMode != domain.ModeAgent {
		return nil, nil, apperr.New(apperr.CodeInvalidArgument, "medium override is only valid for agent mode tasks")
	}
	if strings.TrimSpace(task.RunbookTemplateID) != "" {
		return nil, nil, apperr.New(apperr.CodeInvalidArgument, "medium override is not valid for runbook-expanded tasks")
	}
	steps, err := s.steps.ListByTaskID(ctx, task.ID)
	if err != nil {
		return nil, nil, wrapExecError(err, "list execution steps failed")
	}
	if len(steps) != 1 {
		return nil, nil, apperr.New(apperr.CodeInvalidArgument, "medium override is only valid for single-step tasks")
	}
	spec, err := loadEnabledCommandSpec(ctx, s.specs, task.CommandSpecID)
	if err != nil {
		return nil, nil, wrapExecError(err, "load command spec failed")
	}
	medium, err := s.media.GetByID(ctx, strings.TrimSpace(mediumID))
	if err != nil {
		return nil, nil, wrapExecError(err, "load execution medium failed")
	}
	if err := mediumSupportsSpec(medium, spec); err != nil {
		return nil, nil, wrapExecError(err, "medium does not support command spec")
	}
	// 风险容量：确认不重估风险，介体上限必须容纳任务既有 risk_level。
	if medium.MaxRiskLevel.IsValid() && domain.RiskRank(task.RiskLevel) > domain.RiskRank(medium.MaxRiskLevel) {
		return nil, nil, apperr.New(apperr.CodeFailedPrecondition,
			fmt.Sprintf("medium %s max_risk_level %s cannot host task risk_level %s", medium.MediumID, medium.MaxRiskLevel, task.RiskLevel))
	}
	// 维度相干性：任务创建时的维度约束（environment 字段 + parameters 内 region/network_zone）。
	region, _ := task.Parameters["region"].(string)
	networkZone, _ := task.Parameters["network_zone"].(string)
	if compatible, _, conflictDim := mediumDimensionMatch(medium, task.Environment, region, networkZone); !compatible {
		return nil, nil, apperr.New(apperr.CodeFailedPrecondition,
			fmt.Sprintf("medium %s dimension %s conflicts with task constraint", medium.MediumID, conflictDim))
	}
	return medium, &steps[0], nil
}

// Confirm 确认或拒绝待执行任务。
func (s *TaskService) Confirm(ctx context.Context, taskID string, actor Actor, in ConfirmTaskInput) (*TaskDTO, error) {
	if s == nil || s.tasks == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "execution service is not enabled")
	}
	// 批次 G2：写动作对象级收窄——确认/拒绝同一闸门，404 先于 403。
	if err := s.checkWriteScope(ctx, taskID, actor.UserID); err != nil {
		return nil, err
	}
	if !in.Confirm {
		return s.rejectTask(ctx, taskID, actor)
	}
	if strings.TrimSpace(in.ConfirmText) != confirmTextRequired {
		return nil, apperr.New(apperr.CodeInvalidArgument, "confirm_text must be CONFIRM")
	}
	now := s.now()
	from, to, err := domain.TransitionForAction(domain.ActionConfirm)
	if err != nil {
		return nil, wrapExecError(err, "confirm execution task failed")
	}
	mutate := func(t *domain.Task) {
		t.ConfirmedBy = strings.TrimSpace(actor.UserID)
		t.ConfirmedAt = &now
		if t.ExecutionMode == domain.ModeAgent || t.ExecutionMode == domain.ModeAdapter {
			t.DispatchStatus = domain.DispatchPending
		}
		t.UpdatedAt = now
	}
	auditPayload := map[string]any{"status": string(to), "result": "success"}

	var task *domain.Task
	mediumOverrideID := strings.TrimSpace(in.MediumID)
	if mediumOverrideID == "" {
		task, err = s.tasks.UpdateStatusIf(ctx, strings.TrimSpace(taskID), from, to, mutate)
	} else {
		// 批次 J4 确认时介体覆盖：全部校验前置，步骤介体+任务介体+状态 CAS 同事务。
		var loadErr error
		task, loadErr = s.tasks.GetByID(ctx, strings.TrimSpace(taskID))
		if loadErr != nil {
			return nil, wrapExecError(loadErr, "load execution task failed")
		}
		medium, step, vErr := s.validateMediumOverride(ctx, task, mediumOverrideID)
		if vErr != nil {
			return nil, vErr
		}
		previousMedium := task.MediumID
		// 风险在创建时分类且确认不重估——审计记录的是覆盖前已确认的风险级别。
		taskRiskLevel := string(task.RiskLevel)
		overrideMutate := func(t *domain.Task) {
			mutate(t)
			t.MediumID = medium.MediumID
		}
		task, err = s.mediumOverrideTx.UpdateStepMediumAndTransition(ctx, task.ID, step.ID, medium.MediumID, from, to, overrideMutate)
		auditPayload["medium_override"] = map[string]any{
			"from": previousMedium, "to": medium.MediumID, "risk_level": taskRiskLevel,
		}
	}
	if err != nil {
		return nil, wrapExecError(err, "confirm execution task failed")
	}
	s.recordAudit(ctx, task.ID, actor.UserID, AuditConfirm, auditPayload)
	dto := ToTaskDTO(*task)
	return &dto, nil
}

func (s *TaskService) rejectTask(ctx context.Context, taskID string, actor Actor) (*TaskDTO, error) {
	now := s.now()
	from, to, err := domain.TransitionForAction(domain.ActionReject)
	if err != nil {
		return nil, wrapExecError(err, "reject execution task failed")
	}
	task, err := s.tasks.UpdateStatusIf(ctx, strings.TrimSpace(taskID), from, to, func(t *domain.Task) {
		t.UpdatedAt = now
	})
	if err != nil {
		return nil, wrapExecError(err, "reject execution task failed")
	}
	s.recordAudit(ctx, task.ID, actor.UserID, AuditReject, map[string]any{"status": string(to), "result": "success"})
	dto := ToTaskDTO(*task)
	return &dto, nil
}
