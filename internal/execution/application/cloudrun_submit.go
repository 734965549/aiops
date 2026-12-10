package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// submitSegment 提交段：拾取 dispatch 待执行的 adapter 任务，下发下一个可执行步骤。
// 提交前提：任务无 running 步骤（防重提的负载不变量，替代 lease 语义）。
func (w *CloudRunWorker) submitSegment(ctx context.Context, medium *domain.ExecutionMedium) {
	log := logger.From(ctx)
	task, err := w.adapterTasks.FindDispatchableAdapterTask(ctx, medium.MediumID)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			log.Warn("cloudrun find dispatchable task failed", logger.String("medium_id", medium.MediumID), logger.Error(err))
		}
		return
	}
	executable := domain.CanExecute(task.Status) || task.Status == domain.StatusRunning ||
		task.Status == domain.StatusRollbackRunning
	if !executable || task.DispatchStatus != domain.DispatchPending {
		return
	}
	steps, err := w.dispatch.steps.ListByTaskID(ctx, task.ID)
	if err != nil {
		log.Warn("cloudrun list steps failed", logger.String("task_id", task.ID), logger.Error(err))
		return
	}
	for _, st := range steps {
		if st.Status == domain.StepRunning {
			return // 有步骤在途——防重提不变量
		}
	}
	step, found := selectExecutableStep(steps, task.Status)
	if !found {
		return
	}
	w.submitStep(ctx, medium, task, step)
}

// submitStep 单步骤提交：构建脚本→解析凭据→EnsureScript→ExecuteScript→状态落账。
func (w *CloudRunWorker) submitStep(ctx context.Context, medium *domain.ExecutionMedium, task *domain.Task, step domain.Step) {
	log := logger.From(ctx)
	instanceID := stringValue(task.Parameters["instance_id"])
	if instanceID == "" {
		w.failStepPermanent(ctx, task, &step, "cloudrun task requires parameters.instance_id")
		return
	}
	spec, err := loadEnabledCommandSpec(ctx, w.dispatch.specs, step.CommandSpecID)
	if err != nil {
		w.failStepPermanent(ctx, task, &step, "command spec is not enabled or missing")
		return
	}
	argv, err := BuildCommandArgv(step.CommandTemplate, step.Arguments)
	if err != nil {
		w.failStepPermanent(ctx, task, &step, fmt.Sprintf("build command argv failed: %v", err))
		return
	}
	cred, err := w.creds.ResolveHuaweiCloud(ctx, medium.IntegrationAccountID)
	if err != nil {
		w.retryOrFailSubmit(ctx, task, &step, "resolve huawei credential failed", err)
		return
	}
	region := strings.TrimSpace(medium.Region)
	content := buildShellScript(argv, step.WorkingDir)
	scriptName := cloudrunScriptName(step.ID)

	scriptUUID, err := w.coc.EnsureScript(ctx, cred, region, scriptName, content, string(spec.RiskLevel))
	if err != nil {
		w.retryOrFailSubmit(ctx, task, &step, "ensure coc script failed", err)
		return
	}
	timeoutSec := clampCOCTimeout(step.TimeoutSeconds)
	executeUUID, err := w.coc.ExecuteScript(ctx, cred, region, scriptUUID, instanceID, timeoutSec)
	if err != nil {
		w.retryOrFailSubmit(ctx, task, &step, "execute coc script failed", err)
		return
	}

	now := w.now()
	vendorExecution := map[string]any{
		"vendor":       "huawei_coc",
		"script_uuid":  scriptUUID,
		"execute_uuid": executeUUID,
		"instance_id":  instanceID,
		"region":       region,
		"attempts":     vendorAttempts(step.Output) + 1,
		"submitted_at": now.UTC().Format(time.RFC3339),
		"timeout_sec":  timeoutSec,
	}

	firstStart := task.Status != domain.StatusRunning && task.Status != domain.StatusRollbackRunning
	if firstStart {
		to, transErr := domain.TransitionExecute(task.Status)
		if transErr != nil {
			log.Warn("cloudrun task start transition rejected", logger.String("task_id", task.ID), logger.Error(transErr))
			return
		}
		task.Status = to
	}
	if task.StartedAt == nil {
		task.StartedAt = &now
	}
	task.UpdatedAt = now
	if err := w.dispatch.tasks.Update(ctx, task); err != nil {
		log.Warn("cloudrun mark task leased failed", logger.String("task_id", task.ID), logger.Error(err))
		return
	}

	step.Status = domain.StepRunning
	step.StartedAt = &now
	step.UpdatedAt = now
	output := cloneMap(step.Output)
	output["vendor_execution"] = vendorExecution
	step.Output = output
	if err := w.dispatch.steps.Update(ctx, &step); err != nil {
		log.Warn("cloudrun mark step running failed", logger.String("step_id", step.ID), logger.Error(err))
		return
	}

	if firstStart && task.SourceType == domain.SourceAlert && task.SourceID != "" {
		taskID := task.ID
		w.dispatch.recordTimeline(ctx, "execution_started", task.SourceID, taskID, func() error {
			return w.dispatch.timelineWriter.RecordExecutionStarted(ctx, task.SourceID, Actor{UserID: "cloudrun-worker"}, taskID, map[string]any{
				"execution_id":   taskID,
				"operation_type": string(task.OperationType),
				"medium_id":      medium.MediumID,
				"adapter":        "huawei_coc",
			})
		})
	}
	if w.audit != nil {
		_ = w.audit.Record(ctx, AuditRecord{
			ResourceType: "execution", ResourceID: task.ID, Action: AuditCloudRunDispatch, UserID: "",
			Payload: map[string]any{
				"task_id": task.ID, "step_id": step.ID, "medium_id": medium.MediumID,
				"adapter": "huawei_coc", "execute_uuid": executeUUID, "instance_id": instanceID,
				"command_spec_id": spec.CommandSpecID,
			},
		})
	}
}

// retryOrFailSubmit 提交失败重试计数（步内 output 记账）；超预算判步骤失败收敛。
func (w *CloudRunWorker) retryOrFailSubmit(ctx context.Context, task *domain.Task, step *domain.Step, op string, cause error) {
	attempts := vendorAttempts(step.Output) + 1
	output := cloneMap(step.Output)
	vendor := map[string]any{"vendor": "huawei_coc", "attempts": attempts, "last_error": op}
	output["vendor_execution"] = vendor
	step.Output = output
	step.UpdatedAt = w.now()
	if err := w.dispatch.steps.Update(ctx, step); err != nil {
		logger.From(ctx).Warn("cloudrun record submit attempt failed", logger.String("step_id", step.ID), logger.Error(err))
		return
	}
	logger.From(ctx).Warn("cloudrun submit attempt failed",
		logger.String("step_id", step.ID), logger.String("operation", op), logger.Int("attempts", attempts), logger.Error(cause))
	if attempts >= w.maxSubmitAttempts {
		w.failStepPermanent(ctx, task, step, fmt.Sprintf("%s after %d submit attempts", op, attempts))
	}
}

// failStepPermanent 永久性失败（参数缺失/规格禁用/重试耗尽）：直接走共享落账判失败。
func (w *CloudRunWorker) failStepPermanent(ctx context.Context, task *domain.Task, step *domain.Step, message string) {
	output := cloneMap(step.Output)
	output["result_summary"] = message
	freshTask, err := w.dispatch.tasks.GetByID(ctx, task.ID)
	if err != nil || freshTask.Status.IsTerminal() {
		return
	}
	// 步骤尚未 running（未提交）——标记 running 起点使落账语义一致。
	now := w.now()
	if step.StartedAt == nil {
		step.StartedAt = &now
	}
	_, _ = w.dispatch.settleStepResult(ctx, freshTask, step, stepSettlement{
		success:       false,
		output:        output,
		errorMessage:  message,
		resultSummary: message,
		actorLabel:    "cloudrun-worker",
		timelineMeta:  map[string]any{"adapter": "huawei_coc"},
	})
}
