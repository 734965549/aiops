package domain

import (
	"reflect"
	"testing"
)

func dagSteps(specs ...struct {
	id    string
	deps  []string
	st    StepStatus
	order int
}) []Step {
	out := []Step{}
	for _, s := range specs {
		st := Step{
			ID: s.id, StepOrder: s.order, Status: s.st, Phase: StepPhaseForward,
			DependsOn: s.deps,
		}
		if st.DependsOn == nil {
			st.DependsOn = []string{}
		}
		out = append(out, st)
	}
	return out
}

func TestValidateDAGAcceptsValidGraphs(t *testing.T) {
	for _, refs := range [][]DepRef{
		{{ID: "a"}, {ID: "b", DependsOn: []string{"a"}}, {ID: "c", DependsOn: []string{"a", "b"}}},
		{{ID: "a"}, {ID: "b"}, {ID: "c"}},                // 全根并行
		{{ID: "a", DependsOn: []string{"b"}}, {ID: "b"}}, // 声明顺序无关
	} {
		if err := ValidateDAG(refs); err != nil {
			t.Fatalf("valid graph rejected: %v", err)
		}
	}
}

func TestValidateDAGRejectsCycles(t *testing.T) {
	for name, refs := range map[string][]DepRef{
		"self":     {{ID: "a", DependsOn: []string{"a"}}},
		"two-node": {{ID: "a", DependsOn: []string{"b"}}, {ID: "b", DependsOn: []string{"a"}}},
		"three":    {{ID: "a", DependsOn: []string{"c"}}, {ID: "b", DependsOn: []string{"a"}}, {ID: "c", DependsOn: []string{"b"}}},
	} {
		if err := ValidateDAG(refs); err == nil {
			t.Fatalf("%s cycle must be rejected", name)
		}
	}
}

func TestValidateDAGRejectsUnknownAndDuplicateDeps(t *testing.T) {
	if err := ValidateDAG([]DepRef{{ID: "a", DependsOn: []string{"ghost"}}}); err == nil {
		t.Fatal("unknown dependency must be rejected")
	}
	if err := ValidateDAG([]DepRef{{ID: "a"}, {ID: "b", DependsOn: []string{"a", "a"}}}); err == nil {
		t.Fatal("duplicate dependency must be rejected")
	}
	if err := ValidateDAG([]DepRef{{ID: "a"}, {ID: "a"}}); err == nil {
		t.Fatal("duplicate step id must be rejected")
	}
}

func TestExecutableStepsRootsAllParallel(t *testing.T) {
	steps := dagSteps(
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"a", nil, StepPending, 1},
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"b", nil, StepPending, 2},
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"c", nil, StepPending, 3},
	)
	got := ExecutableSteps(steps, StepPhaseForward)
	if len(got) != 3 {
		t.Fatalf("all roots executable in parallel, got %d", len(got))
	}
	if got[0].ID != "a" || got[1].ID != "b" || got[2].ID != "c" {
		t.Fatalf("deterministic order by step_order: %v", []string{got[0].ID, got[1].ID, got[2].ID})
	}
}

func TestExecutableStepsDependencyGating(t *testing.T) {
	mk := func(aStatus StepStatus) []Step {
		return dagSteps(
			struct {
				id    string
				deps  []string
				st    StepStatus
				order int
			}{"diag", nil, aStatus, 1},
			struct {
				id    string
				deps  []string
				st    StepStatus
				order int
			}{"exec", []string{"diag"}, StepPending, 2},
		)
	}
	// 依赖 pending 时仅依赖自身可执行；running 时无可执行（在途非 pending）。
	if got := ExecutableSteps(mk(StepPending), StepPhaseForward); len(got) != 1 || got[0].ID != "diag" {
		t.Fatalf("dep pending: only diag executable, got %v", ids(got))
	}
	if got := ExecutableSteps(mk(StepRunning), StepPhaseForward); len(got) != 0 {
		t.Fatalf("dep running: nothing executable (in-flight not pending), got %v", ids(got))
	}
	// 依赖 success 后下游解锁。
	got := ExecutableSteps(mk(StepSuccess), StepPhaseForward)
	if len(got) != 1 || got[0].ID != "exec" {
		t.Fatalf("dep success unlocks downstream: %v", ids(got))
	}
	// 依赖 failed 下游永远不可执行（fail 语义沿链传播）。
	if got := ExecutableSteps(mk(StepFailed), StepPhaseForward); len(got) != 0 {
		t.Fatalf("failed dep must block forever: %v", ids(got))
	}
}

func TestExecutableStepsFailFastGate(t *testing.T) {
	// 相位内任一步骤失败——即使独立分支依赖满足也不再派发。
	steps := dagSteps(
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"a", nil, StepFailed, 1},
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"b", nil, StepPending, 2}, // 独立根，依赖空洞足
	)
	if got := ExecutableSteps(steps, StepPhaseForward); len(got) != 0 {
		t.Fatalf("fail-fast gate must block all dispatch after failure: %v", ids(got))
	}
}

func TestExecutableStepsPhaseIsolation(t *testing.T) {
	// 回滚相位的失败不影响正向可执行计算（相位独立）。
	steps := dagSteps(
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"f1", nil, StepPending, 1},
	)
	rollbackStep := Step{ID: "r1", StepOrder: 2, Status: StepFailed, Phase: StepPhaseRollback, DependsOn: []string{}}
	steps = append(steps, rollbackStep)
	if got := ExecutableSteps(steps, StepPhaseForward); len(got) != 1 {
		t.Fatalf("rollback phase failure must not gate forward: %v", ids(got))
	}
	if got := ExecutableSteps(steps, StepPhaseRollback); len(got) != 0 {
		t.Fatalf("rollback phase failure gates rollback itself: %v", ids(got))
	}
}

func TestExecutableStepsMissingDepFailClosed(t *testing.T) {
	// 依赖引用不存在（数据完整性损坏）——fail-closed 不可执行而非放行。
	steps := dagSteps(
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"a", []string{"ghost"}, StepPending, 1},
	)
	if got := ExecutableSteps(steps, StepPhaseForward); len(got) != 0 {
		t.Fatalf("missing dep must fail-closed: %v", ids(got))
	}
}

func TestPhaseTerminalStateHealthyChainNotTerminal(t *testing.T) {
	// 健康链 mid-flight：A success B pending(dep满足) C pending(dep未满足)——非终态。
	steps := dagSteps(
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"a", nil, StepSuccess, 1},
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"b", []string{"a"}, StepPending, 2},
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"c", []string{"b"}, StepPending, 3},
	)
	terminal, _ := PhaseTerminalState(steps, StepPhaseForward)
	if terminal {
		t.Fatal("executable chain must not be terminal")
	}
}

func TestPhaseTerminalStateAllSuccess(t *testing.T) {
	steps := dagSteps(
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"a", nil, StepSuccess, 1},
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"b", []string{"a"}, StepSuccess, 2},
	)
	terminal, allSuccess := PhaseTerminalState(steps, StepPhaseForward)
	if !terminal || !allSuccess {
		t.Fatalf("all success: terminal=%v allSuccess=%v", terminal, allSuccess)
	}
}

func TestPhaseTerminalStateFailureWithBlockedBranches(t *testing.T) {
	// A 失败、B 依赖 A 被阻断、D 独立分支依赖空洞满足（fail-fast 永不再派发）——
	// drain 完成（无 running）即终态且非全成功。
	steps := dagSteps(
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"a", nil, StepFailed, 1},
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"b", []string{"a"}, StepPending, 2},
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"d", nil, StepPending, 3},
	)
	terminal, allSuccess := PhaseTerminalState(steps, StepPhaseForward)
	if !terminal {
		t.Fatal("failed phase with no running must be terminal")
	}
	if allSuccess {
		t.Fatal("failure present must not report success")
	}
}

func TestPhaseTerminalStateRunningBlocksTerminal(t *testing.T) {
	steps := dagSteps(
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"a", nil, StepFailed, 1},
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"b", nil, StepRunning, 2}, // 并行分支在途 drain 中
	)
	terminal, _ := PhaseTerminalState(steps, StepPhaseForward)
	if terminal {
		t.Fatal("in-flight drain must not be terminal")
	}
}

func TestReverseTopoOrderLinearChain(t *testing.T) {
	steps := dagSteps(
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"a", nil, StepPending, 1},
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"b", []string{"a"}, StepPending, 2},
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"c", []string{"b"}, StepPending, 3},
	)
	got, err := ReverseTopoOrder(steps)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"c", "b", "a"}) {
		t.Fatalf("linear chain reverse: %v", got)
	}
}

func TestReverseTopoOrderDiamond(t *testing.T) {
	// 钻石：a → b,c → d。正向 topo a,b,c,d（或 a,c,b,d 按 order）——逆拓扑 d 最先 a 最后。
	steps := dagSteps(
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"a", nil, StepPending, 1},
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"b", []string{"a"}, StepPending, 2},
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"c", []string{"a"}, StepPending, 3},
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"d", []string{"b", "c"}, StepPending, 4},
	)
	got, err := ReverseTopoOrder(steps)
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != "d" || got[len(got)-1] != "a" {
		t.Fatalf("diamond reverse must start with join end with root: %v", got)
	}
	// b/c 必须在 a 之前且都在 d 之后。
	pos := map[string]int{}
	for i, id := range got {
		pos[id] = i
	}
	if pos["b"] < pos["d"] || pos["c"] < pos["d"] || pos["b"] > pos["a"] || pos["c"] > pos["a"] {
		t.Fatalf("dependency order violated in reverse: %v", got)
	}
}

func TestReverseTopoOrderRejectsCycle(t *testing.T) {
	steps := dagSteps(
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"a", []string{"b"}, StepPending, 1},
		struct {
			id    string
			deps  []string
			st    StepStatus
			order int
		}{"b", []string{"a"}, StepPending, 2},
	)
	if _, err := ReverseTopoOrder(steps); err == nil {
		t.Fatal("cyclic graph must be rejected")
	}
}

func TestSynthesizeLinearDeps(t *testing.T) {
	got := SynthesizeLinearDeps([]string{"a", "b", "c"})
	want := map[string][]string{"a": {}, "b": {"a"}, "c": {"b"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("linear synthesis: %v", got)
	}
	if got := SynthesizeLinearDeps(nil); len(got) != 0 {
		t.Fatalf("empty input: %v", got)
	}
}

func ids(steps []Step) []string {
	out := []string{}
	for _, st := range steps {
		out = append(out, st.ID)
	}
	return out
}
