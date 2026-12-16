package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// task_retry.go 批次 L5d：失败步骤手动重试（ops/execution-contract.md §3.5）。
//
// 语义要点：
//   - 仅 failed 任务（相位已 drain 到终态）的未容忍 failed 正向步骤可重试；
//   - 步骤复位 pending（attempt+1、证据清空，历史轮次日志按 attempt 保留），
//     任务 failed→running 复活——二者同一事务（StepRetryTransactor）；
//   - 重试是真实生产动作：medium 及以上风险任务必须携带 CONFIRM 文本，权限沿用 confirm；
//   - 重试前复核步骤命令规格仍启用且参数可渲染——规格已被禁用时拒绝并提示修复，
//     而不是复活后让每次 agent 轮询都因"规格不可用"报错；
//   - 重试不重新触发审批：审批授权的是任务计划，重试重放同一计划的同一步骤（契约登记）。

// RetryStepInput 重试入参。
type RetryStepInput struct {
	ConfirmText string
}

func (s *TaskService) stepRetryTransactor() (domain.StepRetryTransactor, bool) {
	if s == nil || s.tasks == nil {
		return nil, false
	}
	tx, ok := s.tasks.(domain.StepRetryTransactor)
	return tx, ok
}

// RetryStep 重试失败步骤：failed 任务 → running，步骤 failed → pending（attempt+1）。
func (s *TaskService) RetryStep(ctx context.Context, taskID, stepID string, actor Actor, in RetryStepInput) (*TaskDetailDTO, error) {
	if s == nil || s.tasks == nil || s.steps == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "execution service is not enabled")
	}
	tx, ok := s.stepRetryTransactor()
	if !ok {
		return nil, apperr.New(apperr.CodeUnavailable, "step retry is not configured")
	}
	taskID, stepID = strings.TrimSpace(taskID), strings.TrimSpace(stepID)
	task, err := s.tasks.GetByID(ctx, taskID)
	if err != nil {
		return nil, wrapExecError(err, "load execution task failed")
	}
	// 写动作对象级收窄（批次 G2）：与详情同一谓词，存在性已由上方装载保证（404 先于 403）。
	if err := s.checkDetailScope(ctx, taskID, actor.UserID); err != nil {
		return nil, err
	}
	if !domain.CanRetryTask(task.Status) {
		return nil, apperr.New(apperr.CodeFailedPrecondition, fmt.Sprintf(
			"task status %q cannot retry steps (only failed; wait for in-flight steps to finish)", task.Status))
	}
	if task.ExecutionMode == domain.ModeSimulated {
		return nil, apperr.New(apperr.CodeFailedPrecondition,
			"simulated-mode tasks run synchronously and do not support step retry")
	}
	if domain.RiskRank(task.RiskLevel) >= domain.RiskRank(domain.RiskMedium) &&
		strings.TrimSpace(in.ConfirmText) != confirmTextRequired {
		return nil, apperr.New(apperr.CodeInvalidArgument, "confirm_text must be CONFIRM for medium or higher risk tasks")
	}
	steps, err := s.steps.ListByTaskID(ctx, taskID)
	if err != nil {
		return nil, wrapExecError(err, "list execution steps failed")
	}
	var target *domain.Step
	for i := range steps {
		if steps[i].ID == stepID {
			target = &steps[i]
			break
		}
	}
	if target == nil {
		return nil, apperr.New(apperr.CodeNotFound, "execution step not found")
	}
	if err := domain.CanRetryStep(*target); err != nil {
		return nil, apperr.New(apperr.CodeFailedPrecondition, err.Error())
	}
	if err := s.verifyRetryable(ctx, *target); err != nil {
		return nil, err
	}

	now := s.now()
	previousAttempt, previousError := target.EffectiveAttempt(), target.ErrorMessage
	reset := domain.ResetStepForRetry(*target, now)
	updated, err := tx.ResetStepAndTransition(ctx, taskID, reset, domain.StatusFailed, domain.StatusRunning, func(t *domain.Task) {
		t.DispatchStatus = domain.DispatchPending
		t.FinishedAt = nil
		t.ErrorMessage = ""
		t.ResultSummary = ""
		t.UpdatedAt = now
	})
	if err != nil {
		return nil, wrapExecError(err, "retry execution step failed")
	}
	s.recordAudit(ctx, taskID, actor.UserID, AuditStepRetry, map[string]any{
		"step_id": target.ID, "step_order": target.StepOrder, "step_name": target.Name,
		"attempt": reset.Attempt, "previous_attempt": previousAttempt,
		"previous_error": truncateRunes(previousError, 512),
		"risk_level":     string(task.RiskLevel),
	})
	if updated.SourceType == domain.SourceAlert && updated.SourceID != "" && s.timeline != nil {
		s.recordExecutionTimeline(ctx, "execution_started", updated.SourceID, taskID, func() error {
			return s.timeline.RecordExecutionStarted(ctx, updated.SourceID, actor, taskID, map[string]any{
				"execution_id": taskID, "operation_type": string(updated.OperationType),
				"retry_step_id": target.ID, "attempt": reset.Attempt,
			})
		})
	}
	return s.buildExecuteResult(ctx, taskID)
}

// verifyRetryable 重试前复核：命令规格仍启用且当前快照参数仍可渲染。
// 非 command 步骤（无 command_spec_id，如模拟步骤）无规格可复核。
func (s *TaskService) verifyRetryable(ctx context.Context, step domain.Step) error {
	if strings.TrimSpace(step.CommandSpecID) == "" || s.specs == nil {
		return nil
	}
	if _, err := loadEnabledCommandSpec(ctx, s.specs, step.CommandSpecID); err != nil {
		return apperr.New(apperr.CodeFailedPrecondition, fmt.Sprintf(
			"step %d (%s) command spec %s is disabled or missing; restore it before retrying", step.StepOrder, step.Name, step.CommandSpecID))
	}
	if _, err := BuildCommandArgv(step.CommandTemplate, step.Arguments); err != nil {
		return wrapExecError(err, fmt.Sprintf("step %d (%s) command can no longer be rendered", step.StepOrder, step.Name))
	}
	return nil
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
