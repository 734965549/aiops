package domain

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// 批次 L5d/L5e/L5f 编排语义钉扎：失败容忍、条件跳过、重试授权豁免、并发上限。

func st(id string, order int, status StepStatus, deps ...string) Step {
	if deps == nil {
		deps = []string{}
	}
	return Step{ID: id, StepOrder: order, Status: status, Phase: StepPhaseForward, DependsOn: deps}
}

func withCond(t *testing.T, s Step, expr string) Step {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(expr), &m); err != nil {
		t.Fatalf("bad condition fixture: %v", err)
	}
	s.Condition = m
	return s
}

func stepIDs(steps []Step) []string {
	out := []string{}
	for _, s := range steps {
		out = append(out, s.ID)
	}
	return out
}

func TestContinueOnFailSatisfiesDependenciesAndKeepsGateOpen(t *testing.T) {
	a := st("a", 1, StepFailed)
	a.ContinueOnFail = true
	b := st("b", 2, StepPending, "a")
	c := st("c", 3, StepPending) // 并行根
	got := stepIDs(ExecutableSteps([]Step{a, b, c}, StepPhaseForward))
	if !reflect.DeepEqual(got, []string{"b", "c"}) {
		t.Fatalf("tolerated failure must unblock downstream and keep gate open: %v", got)
	}
}

func TestHardFailureStillClosesGateAndBlocksDownstream(t *testing.T) {
	a := st("a", 1, StepFailed) // 未声明容忍
	b := st("b", 2, StepPending, "a")
	c := st("c", 3, StepPending)
	if got := ExecutableSteps([]Step{a, b, c}, StepPhaseForward); len(got) != 0 {
		t.Fatalf("hard failure must close the phase gate: %v", stepIDs(got))
	}
	terminal, allSuccess := PhaseTerminalState([]Step{a, b, c}, StepPhaseForward)
	if !terminal || allSuccess {
		t.Fatalf("hard failure with nothing running must terminalize as failed, got terminal=%v success=%v", terminal, allSuccess)
	}
}

func TestToleratedFailureYieldsAllSuccessTerminal(t *testing.T) {
	a := st("a", 1, StepFailed)
	a.ContinueOnFail = true
	b := st("b", 2, StepSuccess, "a")
	terminal, allSuccess := PhaseTerminalState([]Step{a, b}, StepPhaseForward)
	if !terminal || !allSuccess {
		t.Fatalf("tolerated failure must not fail the phase: terminal=%v success=%v", terminal, allSuccess)
	}
	if got := stepIDs(ToleratedFailures([]Step{a, b}, StepPhaseForward)); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("tolerated failures must stay visible: %v", got)
	}
}

func TestToleratedFailureDoesNotMaskSiblingHardFailure(t *testing.T) {
	a := st("a", 1, StepFailed)
	a.ContinueOnFail = true
	b := st("b", 2, StepFailed)
	terminal, allSuccess := PhaseTerminalState([]Step{a, b}, StepPhaseForward)
	if !terminal || allSuccess {
		t.Fatalf("a sibling hard failure must still fail the phase: terminal=%v success=%v", terminal, allSuccess)
	}
}

func TestSkippedDependencySatisfiesDownstream(t *testing.T) {
	a := st("a", 1, StepSkipped)
	b := st("b", 2, StepPending, "a")
	if got := stepIDs(ExecutableSteps([]Step{a, b}, StepPhaseForward)); !reflect.DeepEqual(got, []string{"b"}) {
		t.Fatalf("skipped must count as satisfied (ordering-only semantics): %v", got)
	}
	terminal, allSuccess := PhaseTerminalState([]Step{a, st("b", 2, StepSuccess, "a")}, StepPhaseForward)
	if !terminal || !allSuccess {
		t.Fatalf("skipped steps must not fail the phase: terminal=%v success=%v", terminal, allSuccess)
	}
}

func TestRetryAuthorizationExemptsGateForParallelFailures(t *testing.T) {
	a := st("a", 1, StepFailed)
	b := st("b", 2, StepFailed)
	a = ResetStepForRetry(a, time.Now()) // attempt=2 pending
	steps := []Step{a, b, st("a2", 3, StepPending, "a")}
	got := stepIDs(ExecutableSteps(steps, StepPhaseForward))
	if !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("only the retry-authorized step may bypass the gate (its downstream stays blocked): %v", got)
	}
	terminal, _ := PhaseTerminalState(steps, StepPhaseForward)
	if terminal {
		t.Fatal("a retry-authorized pending step keeps the phase non-terminal")
	}
	// 重试成功后 b 仍失败：下游 a2 继续被门封锁，相位终态 failed。
	steps[0].Status = StepSuccess
	if got := ExecutableSteps(steps, StepPhaseForward); len(got) != 0 {
		t.Fatalf("remaining hard failure must keep blocking downstream: %v", stepIDs(got))
	}
	terminal, allSuccess := PhaseTerminalState(steps, StepPhaseForward)
	if !terminal || allSuccess {
		t.Fatalf("expected failed terminal, got terminal=%v success=%v", terminal, allSuccess)
	}
	// b 也被重试并成功：门打开，下游解锁。
	steps[1] = ResetStepForRetry(steps[1], time.Now())
	steps[1].Status = StepSuccess
	if got := stepIDs(ExecutableSteps(steps, StepPhaseForward)); !reflect.DeepEqual(got, []string{"a2"}) {
		t.Fatalf("gate must reopen once no hard failure remains: %v", got)
	}
}

func TestCanRetryStepRules(t *testing.T) {
	if err := CanRetryStep(st("a", 1, StepFailed)); err != nil {
		t.Fatalf("hard-failed forward step must be retryable: %v", err)
	}
	tolerated := st("t", 1, StepFailed)
	tolerated.ContinueOnFail = true
	for name, step := range map[string]Step{
		"success":   st("s", 1, StepSuccess),
		"pending":   st("p", 1, StepPending),
		"running":   st("r", 1, StepRunning),
		"skipped":   st("k", 1, StepSkipped),
		"tolerated": tolerated,
		"rollback":  {ID: "rb", Status: StepFailed, Phase: StepPhaseRollback},
	} {
		if err := CanRetryStep(step); err == nil {
			t.Fatalf("%s step must not be retryable", name)
		}
	}
	if !CanRetryTask(StatusFailed) || CanRetryTask(StatusRunning) || CanRetryTask(StatusRollbackPending) || CanRetryTask(StatusSuccess) {
		t.Fatal("only failed tasks may retry steps")
	}
	// 复活边不得泄漏进通用流转表：failed 任务绝不可被当作可执行。
	if CanExecute(StatusFailed) {
		t.Fatal("retry must not make failed tasks look executable")
	}
}

func TestResetStepForRetryClearsEvidenceAndBumpsAttempt(t *testing.T) {
	started := time.Now()
	failed := Step{
		ID: "a", Status: StepFailed, Attempt: 0, ErrorMessage: "boom",
		Output: map[string]any{"exit_code": 1}, StartedAt: &started, FinishedAt: &started,
	}
	got := ResetStepForRetry(failed, started)
	if got.Status != StepPending || got.Attempt != 2 || got.ErrorMessage != "" ||
		got.StartedAt != nil || got.FinishedAt != nil || len(got.Output) != 0 {
		t.Fatalf("unexpected reset result: %+v", got)
	}
	if again := ResetStepForRetry(got, started); again.Attempt != 3 {
		t.Fatalf("attempt must keep climbing, got %d", again.Attempt)
	}
}

func TestConditionFalseStepNeverExecutableEvenBeforeSkipPersisted(t *testing.T) {
	a := st("a", 1, StepSuccess)
	a.Output = map[string]any{"exit_code": float64(0)}
	b := withCond(t, st("b", 2, StepPending, "a"), `{"path":"steps.1.output.exit_code","op":"eq","value":1}`)
	if got := ExecutableSteps([]Step{a, b}, StepPhaseForward); len(got) != 0 {
		t.Fatalf("a false condition must fail closed even if skip was not persisted: %v", stepIDs(got))
	}
	// 未持久化的 false 条件不得被误判为"被阻断"而使任务判 failed。
	terminal, allSuccess := PhaseTerminalState([]Step{a, b}, StepPhaseForward)
	if !terminal || !allSuccess {
		t.Fatalf("unpersisted false condition must terminalize as success (skipped), got %v/%v", terminal, allSuccess)
	}
}

func TestConditionTrueStepExecutable(t *testing.T) {
	a := st("a", 1, StepSuccess)
	a.Output = map[string]any{"exit_code": float64(0)}
	b := withCond(t, st("b", 2, StepPending, "a"), `{"path":"steps.1.output.exit_code","op":"eq","value":0}`)
	if got := stepIDs(ExecutableSteps([]Step{a, b}, StepPhaseForward)); !reflect.DeepEqual(got, []string{"b"}) {
		t.Fatalf("true condition must be executable: %v", got)
	}
	if decisions := ResolveSkips([]Step{a, b}, StepPhaseForward); len(decisions) != 0 {
		t.Fatalf("true condition must not be skipped: %+v", decisions)
	}
}

func TestResolveSkipsConditionFalse(t *testing.T) {
	a := st("a", 1, StepFailed)
	a.ContinueOnFail = true
	a.Output = map[string]any{"exit_code": float64(3)}
	b := withCond(t, st("b", 2, StepPending, "a"), `{"path":"steps.1.status","op":"eq","value":"success"}`)
	decisions := ResolveSkips([]Step{a, b}, StepPhaseForward)
	if len(decisions) != 1 || decisions[0].StepID != "b" || decisions[0].Reason != SkipReasonConditionFalse {
		t.Fatalf("unexpected decisions: %+v", decisions)
	}
	if msg := decisions[0].Message(); !strings.Contains(msg, "condition not met") {
		t.Fatalf("message must state the reason: %q", msg)
	}
}

func TestResolveSkipsEvalErrorIsObservable(t *testing.T) {
	a := st("a", 1, StepSuccess)
	a.Output = map[string]any{"result_summary": "text"}
	b := withCond(t, st("b", 2, StepPending, "a"), `{"path":"steps.1.output.result_summary","op":"gt","value":1}`)
	decisions := ResolveSkips([]Step{a, b}, StepPhaseForward)
	if len(decisions) != 1 || decisions[0].Reason != SkipReasonEvalError {
		t.Fatalf("type errors must skip with eval_error: %+v", decisions)
	}
	if msg := decisions[0].Message(); !strings.Contains(msg, "eval_error") || !strings.Contains(msg, "numeric") {
		t.Fatalf("eval_error detail must reach the message: %q", msg)
	}
}

func TestResolveSkipsInvalidStoredConditionFailsClosed(t *testing.T) {
	a := st("a", 1, StepSuccess)
	b := st("b", 2, StepPending, "a")
	b.Condition = map[string]any{"eval": "1+1"}
	decisions := ResolveSkips([]Step{a, b}, StepPhaseForward)
	if len(decisions) != 1 || decisions[0].Reason != SkipReasonInvalidCondition {
		t.Fatalf("corrupt condition must skip as invalid_condition: %+v", decisions)
	}
	if got := ExecutableSteps([]Step{a, b}, StepPhaseForward); len(got) != 0 {
		t.Fatal("corrupt condition must never be executable")
	}
}

func TestResolveSkipsCascadesThroughSkippedOutputs(t *testing.T) {
	a := st("a", 1, StepSuccess)
	a.Output = map[string]any{"flag": false}
	b := withCond(t, st("b", 2, StepPending, "a"), `{"path":"steps.1.output.flag","op":"eq","value":true}`)
	// c 引用被跳过的 b 的输出：恒 false → 级联跳过。
	c := withCond(t, st("c", 3, StepPending, "b"), `{"path":"steps.2.output.exit_code","op":"eq","value":0}`)
	// d 只引用 b 的 status：skipped 状态可被显式观察 → 不跳过。
	d := withCond(t, st("d", 4, StepPending, "b"), `{"path":"steps.2.status","op":"eq","value":"skipped"}`)
	// e 无条件依赖 c：skipped 计为依赖满足 → 正常可执行。
	e := st("e", 5, StepPending, "c")
	decisions := ResolveSkips([]Step{a, b, c, d, e}, StepPhaseForward)
	got := []string{}
	for _, dd := range decisions {
		got = append(got, dd.StepID)
	}
	if !reflect.DeepEqual(got, []string{"b", "c"}) {
		t.Fatalf("expected cascade b,c skipped (d observes status, e unconditional): %v", got)
	}
	applied := ApplySkips([]Step{a, b, c, d, e}, decisions)
	runnable := stepIDs(ExecutableSteps(applied, StepPhaseForward))
	if !reflect.DeepEqual(runnable, []string{"d", "e"}) {
		t.Fatalf("after skips d and e must be executable: %v", runnable)
	}
}

func TestResolveSkipsWaitsForDependenciesAndRespectsGate(t *testing.T) {
	a := st("a", 1, StepRunning)
	b := withCond(t, st("b", 2, StepPending, "a"), `{"path":"steps.1.status","op":"eq","value":"success"}`)
	if got := ResolveSkips([]Step{a, b}, StepPhaseForward); len(got) != 0 {
		t.Fatalf("must not evaluate before dependencies complete: %+v", got)
	}
	// 相位已有未容忍失败：门封锁期间不评估（避免在失败现场固化跳过决策）。
	failed := st("x", 3, StepFailed)
	a.Status = StepSuccess
	if got := ResolveSkips([]Step{a, b, failed}, StepPhaseForward); len(got) != 0 {
		t.Fatalf("must not evaluate while the fail-fast gate is closed: %+v", got)
	}
}

func TestResolveSkipsIgnoresOtherPhaseAndDoesNotMutateInput(t *testing.T) {
	a := st("a", 1, StepSuccess)
	b := withCond(t, st("b", 2, StepPending, "a"), `{"path":"steps.1.status","op":"eq","value":"failed"}`)
	rb := b
	rb.ID, rb.Phase = "rb", StepPhaseRollback
	input := []Step{a, b, rb}
	decisions := ResolveSkips(input, StepPhaseForward)
	if len(decisions) != 1 || decisions[0].StepID != "b" {
		t.Fatalf("unexpected decisions: %+v", decisions)
	}
	if input[1].Status != StepPending {
		t.Fatal("ResolveSkips must be pure")
	}
}

func TestExecutableStepsWithinCapsByRunningCount(t *testing.T) {
	steps := []Step{
		st("a", 1, StepRunning),
		st("b", 2, StepPending),
		st("c", 3, StepPending),
		st("d", 4, StepPending),
	}
	if got := stepIDs(ExecutableStepsWithin(steps, StepPhaseForward, 0)); len(got) != 3 {
		t.Fatalf("0 means unlimited: %v", got)
	}
	if got := stepIDs(ExecutableStepsWithin(steps, StepPhaseForward, 2)); !reflect.DeepEqual(got, []string{"b"}) {
		t.Fatalf("cap 2 with 1 running leaves capacity for exactly 1 (lowest order first): %v", got)
	}
	if got := ExecutableStepsWithin(steps, StepPhaseForward, 1); len(got) != 0 {
		t.Fatalf("saturated cap must yield nothing: %v", stepIDs(got))
	}
	if got := RunningCount(steps, StepPhaseForward); got != 1 {
		t.Fatalf("running count = %d", got)
	}
}

func TestReverseTopoOrderPrunesDependenciesOutsideSucceededSet(t *testing.T) {
	// b 成功但其依赖 a 被跳过（不在成功集）：回滚序推导不得因"未知依赖"失败。
	b := st("b", 2, StepSuccess, "a")
	c := st("c", 3, StepSuccess, "b")
	order, err := ReverseTopoOrder([]Step{b, c})
	if err != nil {
		t.Fatalf("deps outside the succeeded set must be pruned, got %v", err)
	}
	if !reflect.DeepEqual(order, []string{"c", "b"}) {
		t.Fatalf("unexpected rollback order: %v", order)
	}
}
