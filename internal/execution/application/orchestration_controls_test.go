package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 批次 L5d/L5e/L5f 编排控制：失败容忍、手动重试、条件跳过、并发上限的应用层语义钉扎。

// ResetStepAndTransition 内存镜像重试事务：步骤 failed→复位与任务流转同生共死。
func (r *fakeTaskRepo) ResetStepAndTransition(ctx context.Context, taskID string, step domain.Step, fromStatus, toStatus domain.TaskStatus, mutator func(*domain.Task)) (*domain.Task, error) {
	if r.steps == nil {
		return nil, domain.ErrInvalidArgument
	}
	r.mu.Lock()
	task, ok := r.byID[taskID]
	status := domain.TaskStatus("")
	if ok {
		status = task.Status
	}
	r.mu.Unlock()
	if !ok {
		return nil, domain.ErrNotFound
	}
	if status != fromStatus {
		return nil, domain.ErrInvalidTransition
	}
	r.steps.mu.Lock()
	found := false
	for i := range r.steps.rows {
		row := &r.steps.rows[i]
		if row.ID == step.ID && row.TaskID == taskID && row.Status == domain.StepFailed {
			r.steps.rows[i] = step
			found = true
		}
	}
	r.steps.mu.Unlock()
	if !found {
		return nil, domain.ErrInvalidTransition
	}
	return r.UpdateStatusIf(ctx, taskID, fromStatus, toStatus, mutator)
}

type l5Fixture struct {
	dispatch *DispatchService
	tasks    *fakeAgentTaskRepo
	steps    *fakeStepRepo
	agent    *domain.ExecutionAgent
	audit    *recordingAudit
	service  *TaskService
	specs    *fakeSpecReader
}

func newL5Fixture(t *testing.T) *l5Fixture {
	t.Helper()
	svc, tasks, steps, agent := orchestrationFixture()
	agent.FreeSlots = 8
	audit := &recordingAudit{}
	svc.audit = audit
	tasks.fakeTaskRepo.steps = steps
	specs := svc.specs.(*fakeSpecReader)
	taskSvc := NewTaskService(tasks, steps, nil, nil, nil, audit, nil, svc.media, specs)
	taskSvc.now = svc.now
	return &l5Fixture{dispatch: svc, tasks: tasks, steps: steps, agent: agent, audit: audit, service: taskSvc, specs: specs}
}

// seed 按物化后形态种子化任务与步骤（步骤恒携 medium_id/spec/模板/参数）。
func (f *l5Fixture) seed(t *testing.T, risk domain.RiskLevel, maxParallel int, defs ...domain.Step) {
	t.Helper()
	now := time.Now()
	_ = f.tasks.Create(context.Background(), &domain.Task{
		ID: "task-l5", Name: "编排控制", Status: domain.StatusPendingExecute,
		ExecutionMode: domain.ModeAgent, MediumID: "med-1", DispatchStatus: domain.DispatchPending,
		OperationType: domain.OpCommand, RiskLevel: risk, MaxParallel: maxParallel,
		CreatedAt: now, UpdatedAt: now,
	})
	for i, d := range defs {
		d.TaskID = "task-l5"
		if d.StepOrder == 0 {
			d.StepOrder = i + 1
		}
		if d.Status == "" {
			d.Status = domain.StepPending
		}
		if d.Phase == "" {
			d.Phase = domain.StepPhaseForward
		}
		d.ActionType, d.MediumID, d.CommandSpecID = "command", "med-1", "spec-a"
		d.CommandTemplate, d.Arguments = "echo {msg}", map[string]any{"msg": "hi"}
		if d.DependsOn == nil {
			d.DependsOn = []string{}
		}
		d.CreatedAt, d.UpdatedAt = now, now
		if err := f.steps.Create(context.Background(), &d); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *l5Fixture) lease(t *testing.T) *LeaseTaskResult {
	t.Helper()
	leased, err := f.dispatch.Lease(context.Background(), f.agent)
	if err != nil {
		t.Fatal(err)
	}
	return leased
}

func (f *l5Fixture) report(t *testing.T, leased *LeaseTaskResult, status string, exit int, summary string) {
	t.Helper()
	if _, err := f.dispatch.ReportResult(context.Background(), f.agent, "task-l5", ReportResultInput{
		LeaseID: leased.LeaseID, StepID: leased.StepID, Status: status, ExitCode: exit, ResultSummary: summary,
	}); err != nil {
		t.Fatalf("report %s: %v", leased.StepID, err)
	}
}

func (f *l5Fixture) step(id string) domain.Step {
	rows, _ := f.steps.ListByTaskID(context.Background(), "task-l5")
	for _, st := range rows {
		if st.ID == id {
			return st
		}
	}
	return domain.Step{}
}

func (f *l5Fixture) taskStatus() domain.TaskStatus { return f.tasks.byID["task-l5"].Status }

func cond(t *testing.T, expr string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(expr), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// ---- L5d continue_on_fail ----

func TestContinueOnFailLetsDownstreamRunAndTaskSucceeds(t *testing.T) {
	f := newL5Fixture(t)
	f.seed(t, domain.RiskLow, 0,
		domain.Step{ID: "a", ContinueOnFail: true},
		domain.Step{ID: "b", DependsOn: []string{"a"}},
	)
	first := f.lease(t)
	if first.StepID != "a" {
		t.Fatalf("expected step a first, got %q", first.StepID)
	}
	f.report(t, first, "failed", 1, "optional cleanup failed")
	if f.taskStatus() != domain.StatusRunning {
		t.Fatalf("tolerated failure must not terminalize the task, got %s", f.taskStatus())
	}
	second := f.lease(t)
	if second.StepID != "b" {
		t.Fatalf("tolerated failure must unblock downstream, leased %q", second.StepID)
	}
	f.report(t, second, "success", 0, "done")
	task := f.tasks.byID["task-l5"]
	if task.Status != domain.StatusSuccess {
		t.Fatalf("task with only tolerated failures must succeed, got %s", task.Status)
	}
	if task.ResultSummary != "步骤统计：成功 1（1 个步骤失败已按 continue_on_fail 容忍）" {
		t.Fatalf("tolerated failure summary must use phase statistics rather than the last step output: %q", task.ResultSummary)
	}
	if f.step("a").Status != domain.StepFailed {
		t.Fatal("the tolerated step must stay honestly failed")
	}
}

func TestToleratedFailureDoesNotMaskHardFailure(t *testing.T) {
	f := newL5Fixture(t)
	f.seed(t, domain.RiskLow, 0,
		domain.Step{ID: "a", ContinueOnFail: true},
		domain.Step{ID: "b", DependsOn: []string{"a"}},
	)
	f.report(t, f.lease(t), "failed", 1, "optional failed")
	second := f.lease(t)
	f.report(t, second, "failed", 2, "critical failed")
	task := f.tasks.byID["task-l5"]
	if task.Status != domain.StatusFailed {
		t.Fatalf("a hard failure must fail the task, got %s", task.Status)
	}
	if task.ErrorMessage != "critical failed" {
		t.Fatalf("failure message must come from the hard-failed step, got %q", task.ErrorMessage)
	}
}

// ---- L5d 手动重试 ----

func TestRetryRevivesFailedTaskAndFinishesOnSuccess(t *testing.T) {
	f := newL5Fixture(t)
	f.seed(t, domain.RiskLow, 0,
		domain.Step{ID: "a"},
		domain.Step{ID: "b", DependsOn: []string{"a"}},
	)
	f.report(t, f.lease(t), "failed", 1, "boom")
	if f.taskStatus() != domain.StatusFailed {
		t.Fatalf("expected failed, got %s", f.taskStatus())
	}
	if leased := f.lease(t); leased.TaskID != "" {
		t.Fatal("a failed task must not be leasable before retry")
	}

	detail, err := f.service.RetryStep(context.Background(), "task-l5", "a", Actor{UserID: "op-1"}, RetryStepInput{})
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if detail.Task.Status != string(domain.StatusRunning) {
		t.Fatalf("retry must revive the task, got %s", detail.Task.Status)
	}
	task := f.tasks.byID["task-l5"]
	if task.FinishedAt != nil || task.ErrorMessage != "" || task.DispatchStatus != domain.DispatchPending {
		t.Fatalf("revived task must clear the previous terminal bookkeeping: %+v", task)
	}
	a := f.step("a")
	if a.Status != domain.StepPending || a.Attempt != 2 || a.ErrorMessage != "" || a.FinishedAt != nil {
		t.Fatalf("step must be reset for attempt 2: %+v", a)
	}
	var auditPayload map[string]any
	for i, act := range f.audit.actions {
		if act == string(AuditStepRetry) {
			auditPayload = f.audit.payloads[i]
		}
	}
	if auditPayload == nil || auditPayload["previous_error"] != "boom" || auditPayload["attempt"] != 2 {
		t.Fatalf("retry must be audited with the previous attempt's evidence: %+v", auditPayload)
	}

	second := f.lease(t)
	if second.StepID != "a" {
		t.Fatalf("the retried step must be leased again, got %q", second.StepID)
	}
	f.report(t, second, "success", 0, "recovered")
	third := f.lease(t)
	if third.StepID != "b" {
		t.Fatalf("downstream must unblock after a successful retry, got %q", third.StepID)
	}
	f.report(t, third, "success", 0, "done")
	if f.taskStatus() != domain.StatusSuccess {
		t.Fatalf("retry then success must finish the task, got %s", f.taskStatus())
	}
}

func TestRetryRejections(t *testing.T) {
	ctx := context.Background()
	actor := Actor{UserID: "op-1"}

	t.Run("task not failed", func(t *testing.T) {
		f := newL5Fixture(t)
		f.seed(t, domain.RiskLow, 0, domain.Step{ID: "a"})
		_, err := f.service.RetryStep(ctx, "task-l5", "a", actor, RetryStepInput{})
		if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
			t.Fatalf("want FAILED_PRECONDITION, got %v", err)
		}
	})
	t.Run("step not failed", func(t *testing.T) {
		f := newL5Fixture(t)
		f.seed(t, domain.RiskLow, 0, domain.Step{ID: "a", Status: domain.StepSuccess}, domain.Step{ID: "b", Status: domain.StepFailed, DependsOn: []string{"a"}})
		f.tasks.byID["task-l5"].Status = domain.StatusFailed
		_, err := f.service.RetryStep(ctx, "task-l5", "a", actor, RetryStepInput{})
		if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
			t.Fatalf("want FAILED_PRECONDITION, got %v", err)
		}
	})
	t.Run("tolerated failure is not retryable", func(t *testing.T) {
		f := newL5Fixture(t)
		f.seed(t, domain.RiskLow, 0,
			domain.Step{ID: "a", Status: domain.StepFailed, ContinueOnFail: true},
			domain.Step{ID: "b", Status: domain.StepFailed})
		f.tasks.byID["task-l5"].Status = domain.StatusFailed
		_, err := f.service.RetryStep(ctx, "task-l5", "a", actor, RetryStepInput{})
		if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
			t.Fatalf("want FAILED_PRECONDITION, got %v", err)
		}
	})
	t.Run("unknown step", func(t *testing.T) {
		f := newL5Fixture(t)
		f.seed(t, domain.RiskLow, 0, domain.Step{ID: "a", Status: domain.StepFailed})
		f.tasks.byID["task-l5"].Status = domain.StatusFailed
		_, err := f.service.RetryStep(ctx, "task-l5", "ghost", actor, RetryStepInput{})
		if apperr.CodeOf(err) != apperr.CodeNotFound {
			t.Fatalf("want NOT_FOUND, got %v", err)
		}
	})
	t.Run("medium risk requires CONFIRM", func(t *testing.T) {
		f := newL5Fixture(t)
		f.seed(t, domain.RiskMedium, 0, domain.Step{ID: "a", Status: domain.StepFailed})
		f.tasks.byID["task-l5"].Status = domain.StatusFailed
		for _, text := range []string{"", "confirm", "yes"} {
			_, err := f.service.RetryStep(ctx, "task-l5", "a", actor, RetryStepInput{ConfirmText: text})
			if apperr.CodeOf(err) != apperr.CodeInvalidArgument {
				t.Fatalf("confirm_text %q must be rejected (case-sensitive CONFIRM), got %v", text, err)
			}
		}
		if f.step("a").Status != domain.StepFailed || f.taskStatus() != domain.StatusFailed {
			t.Fatal("a rejected retry must leave everything untouched")
		}
		if _, err := f.service.RetryStep(ctx, "task-l5", "a", actor, RetryStepInput{ConfirmText: "CONFIRM"}); err != nil {
			t.Fatalf("CONFIRM must be accepted: %v", err)
		}
	})
	t.Run("disabled command spec blocks revival", func(t *testing.T) {
		f := newL5Fixture(t)
		f.seed(t, domain.RiskLow, 0, domain.Step{ID: "a", Status: domain.StepFailed})
		f.tasks.byID["task-l5"].Status = domain.StatusFailed
		f.specs.specs["spec-a"].Enabled = false
		_, err := f.service.RetryStep(ctx, "task-l5", "a", actor, RetryStepInput{})
		if apperr.CodeOf(err) != apperr.CodeFailedPrecondition || !strings.Contains(err.Error(), "spec-a") {
			t.Fatalf("a disabled spec must be rejected before reviving the task, got %v", err)
		}
		if f.taskStatus() != domain.StatusFailed {
			t.Fatal("rejected retry must not revive the task")
		}
	})
	t.Run("simulated mode", func(t *testing.T) {
		f := newL5Fixture(t)
		f.seed(t, domain.RiskLow, 0, domain.Step{ID: "a", Status: domain.StepFailed})
		f.tasks.byID["task-l5"].Status = domain.StatusFailed
		f.tasks.byID["task-l5"].ExecutionMode = domain.ModeSimulated
		_, err := f.service.RetryStep(ctx, "task-l5", "a", actor, RetryStepInput{})
		if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
			t.Fatalf("want FAILED_PRECONDITION, got %v", err)
		}
	})
	t.Run("rollback phase step", func(t *testing.T) {
		f := newL5Fixture(t)
		f.seed(t, domain.RiskLow, 0, domain.Step{ID: "a", Status: domain.StepFailed, Phase: domain.StepPhaseRollback})
		f.tasks.byID["task-l5"].Status = domain.StatusFailed
		_, err := f.service.RetryStep(ctx, "task-l5", "a", actor, RetryStepInput{})
		if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
			t.Fatalf("want FAILED_PRECONDITION, got %v", err)
		}
	})
}

func TestRetryParallelFailuresOneAtATime(t *testing.T) {
	f := newL5Fixture(t)
	f.seed(t, domain.RiskLow, 0,
		domain.Step{ID: "a"}, domain.Step{ID: "b"},
		domain.Step{ID: "c", DependsOn: []string{"a", "b"}},
	)
	la, lb := f.lease(t), f.lease(t)
	f.report(t, la, "failed", 1, "a down")
	f.report(t, lb, "failed", 1, "b down")
	if f.taskStatus() != domain.StatusFailed {
		t.Fatalf("both branches failed: expected failed, got %s", f.taskStatus())
	}

	ctx := context.Background()
	if _, err := f.service.RetryStep(ctx, "task-l5", "a", Actor{UserID: "op"}, RetryStepInput{}); err != nil {
		t.Fatal(err)
	}
	// b 仍是未容忍失败，但被重试授权的 a 豁免 fail-fast 门：a 可被重新调度。
	again := f.lease(t)
	if again.StepID != "a" {
		t.Fatalf("retry-authorized step must bypass the gate, leased %q", again.StepID)
	}
	f.report(t, again, "success", 0, "a ok")
	if f.taskStatus() != domain.StatusFailed {
		t.Fatalf("b is still failed: the task must settle back to failed, got %s", f.taskStatus())
	}
	if leased := f.lease(t); leased.TaskID != "" {
		t.Fatal("c must stay blocked while b is still failed")
	}

	if _, err := f.service.RetryStep(ctx, "task-l5", "b", Actor{UserID: "op"}, RetryStepInput{}); err != nil {
		t.Fatal(err)
	}
	f.report(t, f.lease(t), "success", 0, "b ok")
	last := f.lease(t)
	if last.StepID != "c" {
		t.Fatalf("gate must reopen once no hard failure remains, leased %q", last.StepID)
	}
	f.report(t, last, "success", 0, "c ok")
	if f.taskStatus() != domain.StatusSuccess {
		t.Fatalf("expected success, got %s", f.taskStatus())
	}
}

func TestRetryLogsKeepPreviousAttempts(t *testing.T) {
	f := newL5Fixture(t)
	logs := &mutableLogRepo{}
	f.dispatch.logs = logs
	f.seed(t, domain.RiskLow, 0, domain.Step{ID: "a"})
	ctx := context.Background()
	first := f.lease(t)
	_ = f.dispatch.AppendLog(ctx, f.agent, "task-l5", AppendLogInput{LeaseID: first.LeaseID, StepID: "a", Stream: "stdout", Sequence: 1, Content: "attempt one"})
	f.report(t, first, "failed", 1, "boom")
	if _, err := f.service.RetryStep(ctx, "task-l5", "a", Actor{UserID: "op"}, RetryStepInput{}); err != nil {
		t.Fatal(err)
	}
	second := f.lease(t)
	_ = f.dispatch.AppendLog(ctx, f.agent, "task-l5", AppendLogInput{LeaseID: second.LeaseID, StepID: "a", Stream: "stdout", Sequence: 1, Content: "attempt two"})
	entries, _ := logs.ListByTaskStep(ctx, "task-l5", "a")
	if len(entries) != 2 || entries[0].Attempt != 1 || entries[1].Attempt != 2 {
		t.Fatalf("historical attempt logs must be preserved and tagged: %+v", entries)
	}
}

// ---- L5e 条件跳过 ----

func TestConditionFalseSkipsStepAndDownstreamProceeds(t *testing.T) {
	f := newL5Fixture(t)
	f.seed(t, domain.RiskLow, 0,
		domain.Step{ID: "a"},
		domain.Step{ID: "b", DependsOn: []string{"a"}, Condition: cond(t, `{"path":"steps.1.output.exit_code","op":"eq","value":1}`)},
		domain.Step{ID: "c", DependsOn: []string{"b"}},
	)
	f.report(t, f.lease(t), "success", 0, "ok")
	b := f.step("b")
	if b.Status != domain.StepSkipped {
		t.Fatalf("false condition must persist skipped, got %s", b.Status)
	}
	if !strings.Contains(b.ErrorMessage, "condition not met") || b.Output["skip_reason"] != domain.SkipReasonConditionFalse {
		t.Fatalf("skip must be observable: msg=%q output=%v", b.ErrorMessage, b.Output)
	}
	if f.taskStatus() != domain.StatusRunning {
		t.Fatalf("task must keep orchestrating (c is still runnable), got %s", f.taskStatus())
	}
	next := f.lease(t)
	if next.StepID != "c" {
		t.Fatalf("a skipped dependency must count as satisfied, leased %q", next.StepID)
	}
	f.report(t, next, "success", 0, "ok")
	if f.taskStatus() != domain.StatusSuccess {
		t.Fatalf("skipped steps must not fail the task, got %s", f.taskStatus())
	}
	if !f.audit.hasAction(string(AuditStepSkipped)) {
		t.Fatal("skips must be audited")
	}
}

func TestConditionTrueStepExecutes(t *testing.T) {
	f := newL5Fixture(t)
	f.seed(t, domain.RiskLow, 0,
		domain.Step{ID: "a"},
		domain.Step{ID: "b", DependsOn: []string{"a"}, Condition: cond(t, `{"path":"steps.1.output.exit_code","op":"eq","value":0}`)},
	)
	f.report(t, f.lease(t), "success", 0, "ok")
	next := f.lease(t)
	if next.StepID != "b" {
		t.Fatalf("true condition must execute, leased %q", next.StepID)
	}
	f.report(t, next, "success", 0, "ok")
	if f.taskStatus() != domain.StatusSuccess || f.step("b").Status != domain.StepSuccess {
		t.Fatal("conditional step must run to success")
	}
}

func TestConditionOnToleratedFailureEnablesRecoveryBranch(t *testing.T) {
	f := newL5Fixture(t)
	f.seed(t, domain.RiskLow, 0,
		domain.Step{ID: "a", ContinueOnFail: true},
		domain.Step{ID: "heal", DependsOn: []string{"a"}, Condition: cond(t, `{"path":"steps.1.status","op":"eq","value":"failed"}`)},
		domain.Step{ID: "verify", DependsOn: []string{"a"}, Condition: cond(t, `{"path":"steps.1.status","op":"eq","value":"success"}`)},
	)
	f.report(t, f.lease(t), "failed", 7, "primary failed")
	if f.step("verify").Status != domain.StepSkipped {
		t.Fatalf("verify must be skipped, got %s", f.step("verify").Status)
	}
	heal := f.lease(t)
	if heal.StepID != "heal" {
		t.Fatalf("recovery branch must run when the tolerated step failed, leased %q", heal.StepID)
	}
	f.report(t, heal, "success", 0, "healed")
	if f.taskStatus() != domain.StatusSuccess {
		t.Fatalf("expected success, got %s", f.taskStatus())
	}
}

func TestConditionWaitsUntilDependenciesSatisfied(t *testing.T) {
	f := newL5Fixture(t)
	f.seed(t, domain.RiskLow, 0,
		domain.Step{ID: "a", ContinueOnFail: true},
		domain.Step{ID: "main", DependsOn: []string{"a"}},
		domain.Step{ID: "verify", DependsOn: []string{"main"}, Condition: cond(t, `{"path":"steps.1.status","op":"eq","value":"success"}`)},
	)
	f.report(t, f.lease(t), "failed", 7, "optional probe failed")
	if f.step("verify").Status != domain.StepPending {
		t.Fatalf("verify must wait for its dependency before condition evaluation, got %s", f.step("verify").Status)
	}
	mainStep := f.lease(t)
	if mainStep.StepID != "main" {
		t.Fatalf("main dependency must be leased next, got %q", mainStep.StepID)
	}
	f.report(t, mainStep, "success", 0, "main ok")
	if f.step("verify").Status != domain.StepSkipped || f.step("verify").Output["skip_reason"] != domain.SkipReasonConditionFalse {
		t.Fatalf("verify must be skipped only after main completes: %+v", f.step("verify"))
	}
	if f.taskStatus() != domain.StatusSuccess {
		t.Fatalf("tolerated failure plus skipped verify must succeed, got %s", f.taskStatus())
	}
}

func TestConditionEvalErrorSkipsWithObservableReason(t *testing.T) {
	f := newL5Fixture(t)
	f.seed(t, domain.RiskLow, 0,
		domain.Step{ID: "a"},
		domain.Step{ID: "b", DependsOn: []string{"a"}, Condition: cond(t, `{"path":"steps.1.output.result_summary","op":"gt","value":3}`)},
	)
	f.report(t, f.lease(t), "success", 0, "all fine")
	b := f.step("b")
	if b.Status != domain.StepSkipped || !strings.Contains(b.ErrorMessage, "eval_error") || b.Output["skip_reason"] != domain.SkipReasonEvalError {
		t.Fatalf("eval error must skip with a visible reason: %+v", b)
	}
	if f.taskStatus() != domain.StatusSuccess {
		t.Fatalf("a skipped last step must terminalize the task as success, got %s", f.taskStatus())
	}
	var detail any
	for i, act := range f.audit.actions {
		if act == string(AuditStepSkipped) {
			detail = f.audit.payloads[i]["detail"]
		}
	}
	if detail == nil {
		t.Fatal("eval_error detail must be audited")
	}
}

func TestConditionCascadeSkipsDependentBranch(t *testing.T) {
	f := newL5Fixture(t)
	f.seed(t, domain.RiskLow, 0,
		domain.Step{ID: "a"},
		domain.Step{ID: "b", DependsOn: []string{"a"}, Condition: cond(t, `{"path":"steps.1.output.exit_code","op":"eq","value":9}`)},
		domain.Step{ID: "c", DependsOn: []string{"b"}, Condition: cond(t, `{"path":"steps.2.output.exit_code","op":"eq","value":0}`)},
	)
	f.report(t, f.lease(t), "success", 0, "ok")
	if f.step("b").Status != domain.StepSkipped || f.step("c").Status != domain.StepSkipped {
		t.Fatalf("referencing a skipped step's output must cascade: b=%s c=%s", f.step("b").Status, f.step("c").Status)
	}
	if f.taskStatus() != domain.StatusSuccess {
		t.Fatalf("cascade to the end must terminalize as success, got %s", f.taskStatus())
	}
}

// failingSkipRepo 在持久化 skipped 状态时失败，模拟落账期数据库故障。
type failingSkipRepo struct {
	*fakeStepRepo
	fail bool
}

func (r *failingSkipRepo) Update(ctx context.Context, step *domain.Step) error {
	if r.fail && step.Status == domain.StepSkipped {
		return errors.New("db unavailable")
	}
	return r.fakeStepRepo.Update(ctx, step)
}

func TestSkipPersistenceFailureSurfacesAndConditionStepNeverRuns(t *testing.T) {
	f := newL5Fixture(t)
	flaky := &failingSkipRepo{fakeStepRepo: f.steps, fail: true}
	f.dispatch.steps = flaky
	f.seed(t, domain.RiskLow, 0,
		domain.Step{ID: "a"},
		domain.Step{ID: "b", DependsOn: []string{"a"}, Condition: cond(t, `{"path":"steps.1.output.exit_code","op":"eq","value":1}`)},
	)
	first := f.lease(t)
	_, err := f.dispatch.ReportResult(context.Background(), f.agent, "task-l5", ReportResultInput{
		LeaseID: first.LeaseID, StepID: first.StepID, Status: "success", ExitCode: 0,
	})
	if err == nil {
		t.Fatal("skip persistence failure must surface to the caller (retryable), not be swallowed")
	}
	// 即使落账失败，条件为 false 的步骤也绝不会被调度执行（fail-closed）。
	if leased := f.lease(t); leased.TaskID != "" {
		t.Fatalf("a false-condition step must never be leased, got %q", leased.StepID)
	}
	// 故障恢复后重试结果回传：重新推导并补齐跳过，任务收尾。
	flaky.fail = false
	if _, err := f.dispatch.ReportResult(context.Background(), f.agent, "task-l5", ReportResultInput{
		LeaseID: first.LeaseID, StepID: first.StepID, Status: "success", ExitCode: 0,
	}); err != nil {
		t.Fatalf("retried report must converge: %v", err)
	}
	if f.step("b").Status != domain.StepSkipped || f.taskStatus() != domain.StatusSuccess {
		t.Fatalf("retry must converge to skipped+success, got b=%s task=%s", f.step("b").Status, f.taskStatus())
	}
}

// ---- L5f 并发上限 ----

func TestMaxParallelLimitsConcurrentLeases(t *testing.T) {
	f := newL5Fixture(t)
	f.seed(t, domain.RiskLow, 2,
		domain.Step{ID: "a"}, domain.Step{ID: "b"}, domain.Step{ID: "c"},
	)
	first, second := f.lease(t), f.lease(t)
	if first.StepID == "" || second.StepID == "" {
		t.Fatal("two leases must be granted within the cap")
	}
	if third := f.lease(t); third.TaskID != "" {
		t.Fatalf("third lease must be refused at cap 2, got step %q", third.StepID)
	}
	f.report(t, first, "success", 0, "ok")
	third := f.lease(t)
	if third.StepID == "" {
		t.Fatal("capacity freed by a finished step must be granted")
	}
	f.report(t, second, "success", 0, "ok")
	f.report(t, third, "success", 0, "ok")
	if f.taskStatus() != domain.StatusSuccess {
		t.Fatalf("expected success, got %s", f.taskStatus())
	}
}

func TestMaxParallelZeroMeansUnlimited(t *testing.T) {
	f := newL5Fixture(t)
	f.seed(t, domain.RiskLow, 0, domain.Step{ID: "a"}, domain.Step{ID: "b"}, domain.Step{ID: "c"})
	for i := 0; i < 3; i++ {
		if f.lease(t).StepID == "" {
			t.Fatalf("lease %d must be granted without a cap", i+1)
		}
	}
}

func TestClaimStepCapIsAtomicBackstopForStaleSnapshots(t *testing.T) {
	f := newL5Fixture(t)
	f.seed(t, domain.RiskLow, 1,
		domain.Step{ID: "a", Status: domain.StepRunning}, domain.Step{ID: "b"},
	)
	task := f.tasks.byID["task-l5"]
	// 认领方持有的是并发度尚未被占满时的陈旧快照：仓储侧原子上限必须兜底拒绝。
	ok, err := claimStep(context.Background(), f.steps, task, "b", time.Now())
	if err != nil || ok {
		t.Fatalf("stale-snapshot claim must be refused by the atomic cap: ok=%v err=%v", ok, err)
	}
	if f.step("b").Status != domain.StepPending {
		t.Fatal("refused claim must not mutate the step")
	}
}

// ---- 日志流游标 ----

func TestStreamLogsDoesNotDropLowerSequenceLinesFromOtherStream(t *testing.T) {
	svc, logs, tasks := streamFixture(t)
	logs.append(domain.LogStreamEntry{LogID: "o-5", TaskID: "task-s1", StepID: "step-1", Stream: "stdout", Sequence: 5, Content: "out5", ObservedAt: time.Now()})
	got := make(chan LogEntryDTO, 8)
	done := make(chan error, 1)
	go func() {
		done <- svc.StreamLogs(context.Background(), "task-s1", "step-1", func(e LogEntryDTO) error {
			got <- e
			return nil
		})
	}()
	time.Sleep(1200 * time.Millisecond)
	// stderr 计数独立从 1 起：后到的低序号行此前会被 sequence 游标静默丢弃。
	logs.append(domain.LogStreamEntry{LogID: "e-1", TaskID: "task-s1", StepID: "step-1", Stream: "stderr", Sequence: 1, Content: "err1", ObservedAt: time.Now()})
	task, _ := tasks.GetByID(context.Background(), "task-s1")
	task.Status = domain.StatusFailed
	_ = tasks.Update(context.Background(), task)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not terminate")
	}
	close(got)
	seen := []string{}
	for e := range got {
		seen = append(seen, e.Content)
	}
	if strings.Join(seen, ",") != "out5,err1" {
		t.Fatalf("lower-sequence line from the other stream must still be pushed, got %v", seen)
	}
}

// ---- 展开物化 ----

func TestRunbookExpansionMaterializesOrchestrationControls(t *testing.T) {
	media, specs := agentRunbookFixture()
	tpl := agentRunbookTemplate()
	tpl.MaxParallel = 3
	tpl.Steps[0].ContinueOnFail = true
	tpl.Steps[1].DependsOn = []int{1}
	tpl.Steps[1].Condition = map[string]any{"path": "steps.1.status", "op": "eq", "value": "success"}
	svc, taskRepo, stepRepo := newAgentRunbookService(media, specs, tpl)
	created, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTaskInput{
		SourceType: "manual", RunbookTemplateID: "tpl-agent", ExecutionMode: "agent",
	})
	if err != nil {
		t.Fatal(err)
	}
	task := taskRepo.byID[created.TaskID]
	if task.MaxParallel != 3 {
		t.Fatalf("max_parallel must snapshot into the task, got %d", task.MaxParallel)
	}
	steps, _ := stepRepo.ListByTaskID(context.Background(), created.TaskID)
	if !steps[0].ContinueOnFail || steps[0].Attempt != 1 {
		t.Fatalf("continue_on_fail/attempt must materialize: %+v", steps[0])
	}
	if steps[1].Condition["op"] != "eq" || steps[0].Condition != nil {
		t.Fatalf("condition must materialize only on the declaring step: %+v / %+v", steps[0].Condition, steps[1].Condition)
	}
}

func TestRunbookExpansionRejectsBadConditions(t *testing.T) {
	cases := map[string]map[string]any{
		"unknown op":      {"path": "steps.1.status", "op": "regex", "value": "x"},
		"future step":     {"path": "steps.2.status", "op": "eq", "value": "success"},
		"unknown step":    {"path": "steps.9.status", "op": "eq", "value": "success"},
		"outside grammar": {"eval": "1+1"},
	}
	for name, c := range cases {
		media, specs := agentRunbookFixture()
		tpl := agentRunbookTemplate()
		tpl.Steps[1].Condition = c
		svc, taskRepo, _ := newAgentRunbookService(media, specs, tpl)
		_, err := svc.Create(context.Background(), Actor{UserID: "u1"}, CreateTaskInput{
			SourceType: "manual", RunbookTemplateID: "tpl-agent", ExecutionMode: "agent",
		})
		if apperr.CodeOf(err) != apperr.CodeInvalidArgument {
			t.Fatalf("%s: want INVALID_ARGUMENT, got %v", name, err)
		}
		if len(taskRepo.byID) != 0 {
			t.Fatalf("%s: rejected expansion must not persist a task", name)
		}
	}
}

func TestSimulatedExecuteHonorsContinueOnFail(t *testing.T) {
	taskRepo := newFakeTaskRepo()
	stepRepo := newFakeStepRepo()
	svc := NewTaskService(taskRepo, stepRepo, &fakeTaskCreator{tasks: taskRepo, steps: stepRepo}, nil, nil, NoopAuditRecorder{}, nil, nil, nil)
	svc.simulate = failingSimulator{failStep: "first"}
	now := time.Now()
	_ = taskRepo.Create(context.Background(), &domain.Task{
		ID: "t-sim", Name: "sim", Status: domain.StatusPendingExecute, ExecutionMode: domain.ModeSimulated,
		RiskLevel: domain.RiskLow, CreatedAt: now, UpdatedAt: now,
	})
	_ = stepRepo.Create(context.Background(), &domain.Step{ID: "s1", TaskID: "t-sim", StepOrder: 1, Name: "first", ContinueOnFail: true, Status: domain.StepPending})
	_ = stepRepo.Create(context.Background(), &domain.Step{ID: "s2", TaskID: "t-sim", StepOrder: 2, Name: "second", Status: domain.StepPending})
	detail, err := svc.Execute(context.Background(), "t-sim", Actor{UserID: "u"})
	if err != nil {
		t.Fatal(err)
	}
	if detail.Task.Status != string(domain.StatusSuccess) || detail.Task.ResultSummary != "步骤统计：成功 1（1 个步骤失败已按 continue_on_fail 容忍）" {
		t.Fatalf("tolerated simulated failure must use phase statistics in the summary: %+v", detail.Task)
	}
	if detail.Steps[0].Status != "failed" || detail.Steps[1].Status != "success" {
		t.Fatalf("failure must stay visible while later steps run: %+v", detail.Steps)
	}
}

type failingSimulator struct{ failStep string }

func (s failingSimulator) Run(_ context.Context, _ domain.Task, step *domain.Step) error {
	if step.Name == s.failStep {
		return errors.New("simulated failure")
	}
	return nil
}
