package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

// kubeexec_execute.go 批次 11：派单段+流式执行 goroutine+日志泵+终态落账。

// dispatchSegment 派单段：拾取 dispatch 待执行的 adapter 任务，起 goroutine 执行下一个可执行步骤。
// 派单前提同 cloudrun：任务无 running 步骤（防重提负载不变量）。
func (w *KubeExecWorker) dispatchSegment(ctx context.Context, medium *domain.ExecutionMedium) {
	log := logger.From(ctx)
	task, err := w.adapterTasks.FindDispatchableAdapterTask(ctx, medium.MediumID)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			log.Warn("kubeexec find dispatchable task failed", logger.String("medium_id", medium.MediumID), logger.Error(err))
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
		log.Warn("kubeexec list steps failed", logger.String("task_id", task.ID), logger.Error(err))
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
	w.launchStep(ctx, medium, task, step)
}

// launchStep 校验参数与凭据后落账 running 态并起执行 goroutine。
func (w *KubeExecWorker) launchStep(ctx context.Context, medium *domain.ExecutionMedium, task *domain.Task, step domain.Step) {
	log := logger.From(ctx)
	podName := stringValue(task.Parameters["pod_name"])
	if podName == "" {
		w.failStepPermanent(ctx, task, &step, "kubeexec task requires parameters.pod_name")
		return
	}
	if _, err := loadEnabledCommandSpec(ctx, w.dispatch.specs, step.CommandSpecID); err != nil {
		w.failStepPermanent(ctx, task, &step, "command spec is not enabled or missing")
		return
	}
	argv, err := BuildCommandArgv(step.CommandTemplate, step.Arguments)
	if err != nil {
		w.failStepPermanent(ctx, task, &step, fmt.Sprintf("build command argv failed: %v", err))
		return
	}
	cred, err := w.creds.ResolveKubeconfig(ctx, medium.IntegrationAccountID)
	if err != nil {
		w.failStepPermanent(ctx, task, &step, fmt.Sprintf("resolve kubeconfig credential failed: %v", err))
		return
	}
	// namespace 优先级：任务参数 > kubeconfig context 默认 > "default"。
	namespace := stringValue(task.Parameters["namespace"])
	if namespace == "" {
		namespace = cred.DefaultNamespace
	}
	if namespace == "" {
		namespace = "default"
	}
	container := stringValue(task.Parameters["container"])

	if !w.markInflight(step.ID) {
		return // 同 worker 已在执行（重启前的 tick 重叠保护）
	}

	now := w.now()
	timeoutSec := step.TimeoutSeconds
	if timeoutSec <= 0 {
		timeoutSec = 600
	}
	vendorExecution := map[string]any{
		"vendor":       "k8s_exec",
		"namespace":    namespace,
		"pod_name":     podName,
		"container":    container,
		"attempts":     kubeexecAttempts(step.Output) + 1,
		"submitted_at": now.UTC().Format(time.RFC3339),
		"timeout_sec":  timeoutSec,
	}

	firstStart := task.Status != domain.StatusRunning && task.Status != domain.StatusRollbackRunning
	if firstStart {
		to, transErr := domain.TransitionExecute(task.Status)
		if transErr != nil {
			w.clearInflight(step.ID)
			log.Warn("kubeexec task start transition rejected", logger.String("task_id", task.ID), logger.Error(transErr))
			return
		}
		task.Status = to
	}
	if task.StartedAt == nil {
		task.StartedAt = &now
	}
	task.UpdatedAt = now
	if err := w.dispatch.tasks.Update(ctx, task); err != nil {
		w.clearInflight(step.ID)
		log.Warn("kubeexec mark task started failed", logger.String("task_id", task.ID), logger.Error(err))
		return
	}

	step.Status = domain.StepRunning
	step.StartedAt = &now
	step.UpdatedAt = now
	output := cloneMap(step.Output)
	output["vendor_execution"] = vendorExecution
	step.Output = output
	if err := w.dispatch.steps.Update(ctx, &step); err != nil {
		w.clearInflight(step.ID)
		log.Warn("kubeexec mark step running failed", logger.String("step_id", step.ID), logger.Error(err))
		return
	}
	_ = w.audit.Record(ctx, AuditRecord{
		ResourceType: "execution", ResourceID: task.ID, Action: AuditKubeExecDispatch, UserID: "",
		Payload: map[string]any{
			"task_id": task.ID, "step_id": step.ID, "namespace": namespace, "pod_name": podName, "container": container,
		},
	})

	target := KubeExecTarget{Namespace: namespace, Pod: podName, Container: container, Argv: argv}
	stepCopy := step
	taskCopy := *task
	credCopy := cred
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		defer w.clearInflight(stepCopy.ID)
		w.runStreamingStep(medium, &taskCopy, &stepCopy, credCopy, target, timeoutSec)
	}()
}

// runStreamingStep 执行 goroutine 主体：超时 ctx→流式 exec→日志泵→终态落账。
// 注意 ctx 语义：用 rootCtx 派生而非 tick ctx——tick 结束不得杀死在途执行。
func (w *KubeExecWorker) runStreamingStep(medium *domain.ExecutionMedium, task *domain.Task, step *domain.Step, cred *KubeClusterCredentials, target KubeExecTarget, timeoutSec int) {
	base := w.rootCtx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(base, time.Duration(timeoutSec)*time.Second)
	defer cancel()
	log := logger.From(ctx)

	pump := newStepLogPump(ctx, w.dispatch.specs, w.dispatch.logs, w.now, task, step)
	result, err := w.client.ExecInPod(ctx, cred, target, pump.handle)
	pump.flush()

	// 终态映射：协议结果优先，错误按分类写失败语义。
	output := cloneMap(step.Output)
	vendor := map[string]any{}
	if raw, ok := output["vendor_execution"].(map[string]any); ok {
		for k, v := range raw {
			vendor[k] = v
		}
	}
	vendor["finished_at"] = w.now().UTC().Format(time.RFC3339)
	output["vendor_execution"] = vendor

	if err == nil && result != nil {
		vendor["exit_code"] = result.ExitCode
		success := result.ExitCode == 0
		summary := fmt.Sprintf("k8s exec exit code %d", result.ExitCode)
		if !success && strings.TrimSpace(result.ServerMessage) != "" {
			summary = fmt.Sprintf("k8s exec exit %d: %s", result.ExitCode, truncateLog(result.ServerMessage, 200))
		}
		errMsg := ""
		if !success {
			errMsg = summary
		}
		w.settle(ctx, task, step, success, output, summary, errMsg)
		return
	}

	execErr := new(KubeExecError)
	switch {
	case errors.As(err, &execErr) && execErr.Kind == KubeExecErrTimeout:
		vendor["error_kind"] = string(execErr.Kind)
		w.settle(ctx, task, step, false, output, "", fmt.Sprintf("k8s exec timeout after %ds (command may still run in pod — orphan semantics)", timeoutSec))
	case errors.As(err, &execErr) && execErr.Kind == KubeExecErrHandshake:
		vendor["error_kind"] = string(execErr.Kind)
		vendor["status_code"] = execErr.StatusCode
		w.settle(ctx, task, step, false, output, "", fmt.Sprintf("k8s exec handshake failed (http %d): %s", execErr.StatusCode, truncateLog(execErr.Message, 200)))
	case errors.As(err, &execErr):
		vendor["error_kind"] = string(execErr.Kind)
		w.settle(ctx, task, step, false, output, "", fmt.Sprintf("k8s exec %s error: %s", execErr.Kind, truncateLog(execErr.Message, 200)))
	default:
		log.Warn("kubeexec unexpected error", logger.String("step_id", step.ID), logger.Error(err))
		w.settle(ctx, task, step, false, output, "", fmt.Sprintf("k8s exec failed: %v", err))
	}
}

// settle 终态落账——走与 agent/cloudrun 共享的 settleStepResult（相位推导+钩子链一致）。
func (w *KubeExecWorker) settle(ctx context.Context, task *domain.Task, step *domain.Step, success bool, output map[string]any, summary, errMsg string) {
	if success {
		output["vendor_execution_result"] = summary
	}
	settleCtx := ctx
	if ctx.Err() != nil {
		// 执行 ctx 已超时——落账必须独立生存期，否则终态永远写不进。
		settleCtx = context.Background()
	}
	in := stepSettlement{
		success: success, output: output, errorMessage: errMsg,
		resultSummary: summary, actorLabel: "kubeexec-worker",
		timelineMeta: map[string]any{"vendor": "k8s_exec"},
	}
	if _, err := w.dispatch.settleStepResult(settleCtx, task, step, in); err != nil {
		logger.From(settleCtx).Warn("kubeexec settle step result failed", logger.String("step_id", step.ID), logger.Error(err))
		return
	}
	_ = w.audit.Record(settleCtx, AuditRecord{
		ResourceType: "execution", ResourceID: task.ID, Action: AuditKubeExecResult, UserID: "",
		Payload: map[string]any{"task_id": task.ID, "step_id": step.ID, "success": success},
	})
}

// failStepPermanent 参数/凭据/模板级永久失败——不重试直接判步骤失败（fail-fast 语义同 cloudrun）。
func (w *KubeExecWorker) failStepPermanent(ctx context.Context, task *domain.Task, step *domain.Step, msg string) {
	output := cloneMap(step.Output)
	in := stepSettlement{
		success: false, output: output, errorMessage: msg, resultSummary: msg,
		actorLabel: "kubeexec-worker", timelineMeta: map[string]any{"vendor": "k8s_exec"},
	}
	if _, err := w.dispatch.settleStepResult(ctx, task, step, in); err != nil {
		logger.From(ctx).Warn("kubeexec fail-step settlement failed", logger.String("step_id", step.ID), logger.Error(err))
	}
}

func kubeexecAttempts(output map[string]any) int {
	if output == nil {
		return 0
	}
	raw, ok := output["vendor_execution"].(map[string]any)
	if !ok {
		return 0
	}
	switch v := raw["attempts"].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return 0
}

// newLogID 日志行业务 ID。
func newLogID() string { return "log-" + uuid.NewString() }
