package application

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// dbexec_execute.go 批次 12：派单段+流式执行 goroutine+日志泵+终态落账。
//
// 与 kubeexec 的关键差异：步骤模板不经 BuildCommandArgv（那是 shell argv 语义）——
// SQL 模板与 arguments 原样传给端口，编译为位置参数+绑定值在 infra 层完成
// （注入防护命门：值永不字符串拼接进 SQL 文本）。

// dispatchSegment 派单段：拾取 dispatch 待执行的 adapter 任务，起 goroutine 执行下一个可执行步骤。
func (w *DBExecWorker) dispatchSegment(ctx context.Context, medium *domain.ExecutionMedium) {
	log := logger.From(ctx)
	task, err := w.adapterTasks.FindDispatchableAdapterTask(ctx, medium.MediumID)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			log.Warn("dbexec find dispatchable task failed", logger.String("medium_id", medium.MediumID), logger.Error(err))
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
		log.Warn("dbexec list steps failed", logger.String("task_id", task.ID), logger.Error(err))
		return
	}
	for _, st := range steps {
		if st.Status == domain.StepRunning {
			return // 有步骤在途——防重不变量
		}
	}
	step, found := selectExecutableStep(steps, task.Status)
	if !found {
		return
	}
	w.launchStep(ctx, medium, task, step)
}

// launchStep 校验模板与凭据后落账 running 态并起执行 goroutine。
func (w *DBExecWorker) launchStep(ctx context.Context, medium *domain.ExecutionMedium, task *domain.Task, step domain.Step) {
	log := logger.From(ctx)
	if _, err := loadEnabledCommandSpec(ctx, w.dispatch.specs, step.CommandSpecID); err != nil {
		w.failStepPermanent(ctx, task, &step, "command spec is not enabled or missing")
		return
	}
	cred, err := w.creds.ResolveDatabase(ctx, medium.IntegrationAccountID)
	if err != nil {
		w.failStepPermanent(ctx, task, &step, fmt.Sprintf("resolve database credential failed: %v", err))
		return
	}

	if !w.markInflight(step.ID) {
		return
	}

	now := w.now()
	timeoutSec := step.TimeoutSeconds
	if timeoutSec <= 0 {
		timeoutSec = 300 // SQL 诊断查询的典型预算低于 shell 命令
	}
	vendorExecution := map[string]any{
		"vendor":       "db_exec",
		"dialect":      string(cred.Dialect),
		"host":         cred.Host,
		"database":     cred.Database,
		"attempts":     dbexecAttempts(step.Output) + 1,
		"submitted_at": now.UTC().Format(time.RFC3339),
		"timeout_sec":  timeoutSec,
	}

	firstStart := task.Status != domain.StatusRunning && task.Status != domain.StatusRollbackRunning
	if firstStart {
		to, transErr := domain.TransitionExecute(task.Status)
		if transErr != nil {
			w.clearInflight(step.ID)
			log.Warn("dbexec task start transition rejected", logger.String("task_id", task.ID), logger.Error(transErr))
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
		log.Warn("dbexec mark task started failed", logger.String("task_id", task.ID), logger.Error(err))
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
		log.Warn("dbexec mark step running failed", logger.String("step_id", step.ID), logger.Error(err))
		return
	}
	// 审计载荷只含连接定位不含用户名——账号引用已由介体绑定关系承载。
	_ = w.audit.Record(ctx, AuditRecord{
		ResourceType: "execution", ResourceID: task.ID, Action: AuditDBExecDispatch, UserID: "",
		Payload: map[string]any{
			"task_id": task.ID, "step_id": step.ID, "dialect": string(cred.Dialect),
			"host": cred.Host, "database": cred.Database,
		},
	})

	in := DBExecInput{
		Credential:     cred,
		SQLTemplate:    step.CommandTemplate,
		Arguments:      step.Arguments,
		TimeoutSeconds: timeoutSec,
	}
	stepCopy := step
	taskCopy := *task
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		defer w.clearInflight(stepCopy.ID)
		w.runStreamingStep(&taskCopy, &stepCopy, in, timeoutSec)
	}()
}

// runStreamingStep 执行 goroutine 主体：超时 ctx→只读执行→行泵→终态落账。
// ctx 用 rootCtx 派生——tick 结束不得杀死在途执行。
func (w *DBExecWorker) runStreamingStep(task *domain.Task, step *domain.Step, in DBExecInput, timeoutSec int) {
	base := w.rootCtx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(base, time.Duration(timeoutSec)*time.Second)
	defer cancel()
	log := logger.From(ctx)

	pump := newStepLogPump(ctx, w.dispatch.specs, w.dispatch.logs, w.now, task, step)
	emit := func(line string) error {
		// 行级协议帧即完整行——直接经泵的 stdout 流写库（帧内已三层脱敏，
		// 泵层 step/spec redaction 叠加不冲突：模式匹配的余量防护）。
		pump.handle("stdout", []byte(line+"\n"))
		return nil
	}
	outcome, err := w.client.ExecuteReadOnly(ctx, in, emit)
	pump.flush()

	output := cloneMap(step.Output)
	vendor := map[string]any{}
	if raw, ok := output["vendor_execution"].(map[string]any); ok {
		for k, v := range raw {
			vendor[k] = v
		}
	}
	vendor["finished_at"] = w.now().UTC().Format(time.RFC3339)
	output["vendor_execution"] = vendor

	if err == nil && outcome != nil {
		vendor["rows"] = outcome.Rows
		vendor["truncated"] = outcome.Truncated
		summary := fmt.Sprintf("query returned %d rows", outcome.Rows)
		if outcome.Truncated {
			summary = fmt.Sprintf("query returned %d rows (truncated)", outcome.Rows)
		}
		w.settle(ctx, task, step, true, output, summary, "")
		return
	}

	execErr := new(DBExecError)
	switch {
	case errors.As(err, &execErr) && execErr.Kind == DBExecErrReadOnlyViolation:
		// 最高审计价值信号：只读强制真实拦截写意图——失败文案显著呈现。
		vendor["error_kind"] = string(execErr.Kind)
		w.settle(ctx, task, step, false, output, "", fmt.Sprintf("READ-ONLY ENFORCEMENT: %s", truncateLog(execErr.Message, 200)))
	case errors.As(err, &execErr) && execErr.Kind == DBExecErrTimeout:
		vendor["error_kind"] = string(execErr.Kind)
		w.settle(ctx, task, step, false, output, "", fmt.Sprintf("query timeout after %ds (database backstop may still kill server-side)", timeoutSec))
	case errors.As(err, &execErr) && execErr.Kind == DBExecErrCompile:
		vendor["error_kind"] = string(execErr.Kind)
		w.settle(ctx, task, step, false, output, "", fmt.Sprintf("sql compile rejected: %s", truncateLog(execErr.Message, 200)))
	case errors.As(err, &execErr):
		vendor["error_kind"] = string(execErr.Kind)
		w.settle(ctx, task, step, false, output, "", fmt.Sprintf("db exec %s error: %s", execErr.Kind, truncateLog(execErr.Message, 200)))
	default:
		log.Warn("dbexec unexpected error", logger.String("step_id", step.ID), logger.Error(err))
		w.settle(ctx, task, step, false, output, "", fmt.Sprintf("db exec failed: %v", err))
	}
}

// settle 终态落账——走与 agent/cloudrun/kubeexec 共享的 settleStepResult。
func (w *DBExecWorker) settle(ctx context.Context, task *domain.Task, step *domain.Step, success bool, output map[string]any, summary, errMsg string) {
	if success {
		output["vendor_execution_result"] = summary
	}
	settleCtx := ctx
	if ctx.Err() != nil {
		settleCtx = context.Background() // 落账独立生存期
	}
	in := stepSettlement{
		success: success, output: output, errorMessage: errMsg,
		resultSummary: summary, actorLabel: "dbexec-worker",
		timelineMeta: map[string]any{"vendor": "db_exec"},
	}
	if _, err := w.dispatch.settleStepResult(settleCtx, task, step, in); err != nil {
		logger.From(settleCtx).Warn("dbexec settle step result failed", logger.String("step_id", step.ID), logger.Error(err))
		return
	}
	_ = w.audit.Record(settleCtx, AuditRecord{
		ResourceType: "execution", ResourceID: task.ID, Action: AuditDBExecResult, UserID: "",
		Payload: map[string]any{"task_id": task.ID, "step_id": step.ID, "success": success},
	})
}

// failStepPermanent 模板/凭据级永久失败——fail-fast 语义同 cloudrun/kubeexec。
func (w *DBExecWorker) failStepPermanent(ctx context.Context, task *domain.Task, step *domain.Step, msg string) {
	output := cloneMap(step.Output)
	in := stepSettlement{
		success: false, output: output, errorMessage: msg, resultSummary: msg,
		actorLabel: "dbexec-worker", timelineMeta: map[string]any{"vendor": "db_exec"},
	}
	if _, err := w.dispatch.settleStepResult(ctx, task, step, in); err != nil {
		logger.From(ctx).Warn("dbexec fail-step settlement failed", logger.String("step_id", step.ID), logger.Error(err))
	}
}

func dbexecAttempts(output map[string]any) int {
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
