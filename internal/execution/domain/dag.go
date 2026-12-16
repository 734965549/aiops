package domain

import (
	"fmt"
	"sort"
)

// dag.go 批次 13：跨介体 DAG 编排的依赖图纯逻辑（批次 L5d/L5e/L5f 演进）。
//
// 语义定稿（计划文件登记，ops/execution-contract.md §3.5-§3.7）：
//   - 依赖满足（stepSatisfied）：被依赖步骤 success，或 skipped（批次 L5e，排序约束语义），
//     或 failed 且声明 continue_on_fail（批次 L5d，失败容忍）；
//     未容忍的 failed/从未运行的依赖使下游永远不可执行（失败沿依赖链自然传播）。
//   - fail-fast 门：相位内存在未容忍的失败（hardFailed）→ 该相位不再产生可执行步骤
//     （在途并行分支跑完，drain 语义见 settleStepResult）；
//     唯一豁免是手动重试授权（pending 且 attempt>1，retryExempt）。
//   - 条件门（批次 L5e）：带 condition 的 pending 步骤仅在条件求值为 true 时才可执行；
//     false/出错一律不可执行（fail-closed），持久化为 skipped 由 ResolveSkips 负责。
//   - 并发上限（批次 L5f）：ExecutableStepsWithin 按 max_parallel 截取，原子兜底在仓储 CAS。
//   - legacy 桥：无任何依赖声明的步骤序列由展开层合成线性链后物化——
//     本文件消费侧不区分来源，depends_on 列即完整依赖事实。
//
// 本文件全部是纯函数：不依赖持久化/时间/随机，重单测钉扎。

// stepPhase 相位归一化：空串（批次 8 前的历史行与展开层物化的默认行）语义即 forward。
// 与持久层/消费方既有惯例一致（selectExecutableStep 等同款默认）。
func stepPhase(st Step) StepPhase {
	if st.Phase == "" {
		return StepPhaseForward
	}
	return st.Phase
}

// DepRef 依赖关系最小输入——模板校验（key 引用）与物化步骤（step_id 引用）共用。
type DepRef struct {
	ID        string
	DependsOn []string
}

// ValidateDAG 校验依赖图结构合法性：未知引用/自依赖/环。
// 返回错误包含具体步骤与路径，供模板校验与展开校验双层使用。
func ValidateDAG(refs []DepRef) error {
	known := map[string]bool{}
	for _, r := range refs {
		if r.ID == "" {
			return fmt.Errorf("dependency graph contains empty step id")
		}
		if known[r.ID] {
			return fmt.Errorf("duplicate step id %q in dependency graph", r.ID)
		}
		known[r.ID] = true
	}
	for _, r := range refs {
		seen := map[string]bool{}
		for _, dep := range r.DependsOn {
			if dep == r.ID {
				return fmt.Errorf("step %q depends on itself", r.ID)
			}
			if !known[dep] {
				return fmt.Errorf("step %q depends on unknown step %q", r.ID, dep)
			}
			if seen[dep] {
				return fmt.Errorf("step %q declares duplicate dependency %q", r.ID, dep)
			}
			seen[dep] = true
		}
	}
	// 环检测：DFS 三色标记。white=未访问 gray=在栈 black=完成。
	const (
		white = 0
		gray  = 1
		black = 2
	)
	color := map[string]int{}
	depsOf := map[string][]string{}
	for _, r := range refs {
		depsOf[r.ID] = r.DependsOn
	}
	var visit func(id string) error
	visit = func(id string) error {
		switch color[id] {
		case gray:
			return fmt.Errorf("dependency cycle detected involving step %q", id)
		case black:
			return nil
		}
		color[id] = gray
		for _, dep := range depsOf[id] {
			if err := visit(dep); err != nil {
				return err
			}
		}
		color[id] = black
		return nil
	}
	// 确定性遍历顺序——错误报告稳定可测。
	ids := make([]string, 0, len(refs))
	for _, r := range refs {
		ids = append(ids, r.ID)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if err := visit(id); err != nil {
			return err
		}
	}
	return nil
}

// stepSatisfied 步骤对下游依赖是否"已满足"：success、skipped（排序约束语义）、
// 或 failed 且声明 continue_on_fail（失败容忍）。
func stepSatisfied(st Step) bool {
	switch st.Status {
	case StepSuccess, StepSkipped:
		return true
	case StepFailed:
		return st.ContinueOnFail
	default:
		return false
	}
}

// hardFailed 未容忍的失败：触发 fail-fast 门，使相位终态判 failed。
func hardFailed(st Step) bool {
	return st.Status == StepFailed && !st.ContinueOnFail
}

// retryExempt 手动重试授权：被重试复位的 pending 步骤（attempt>1）豁免 fail-fast 门，
// 使"仅重试失败步骤"在相位仍存在其它未容忍失败（并行分支同时失败）时可推进。
func retryExempt(st Step) bool {
	return st.Status == StepPending && st.Attempt > 1
}

// phaseSteps 取相位内步骤及其按 ID/按 step_order 的索引。
func phaseSteps(steps []Step, phase StepPhase) (list []Step, byID map[string]Step, byOrder map[int]Step) {
	byID = map[string]Step{}
	byOrder = map[int]Step{}
	for _, st := range steps {
		if stepPhase(st) != phase {
			continue
		}
		list = append(list, st)
		byID[st.ID] = st
		byOrder[st.StepOrder] = st
	}
	return list, byID, byOrder
}

func gateClosed(list []Step) bool {
	for _, st := range list {
		if hardFailed(st) {
			return true
		}
	}
	return false
}

// depsSatisfied 全部依赖满足才算满足；缺失引用（数据完整性损坏）按不满足计——
// fail-closed 方向，宁可阻塞不可放行。
func depsSatisfied(deps []string, byID map[string]Step) bool {
	for _, dep := range deps {
		st, ok := byID[dep]
		if !ok || !stepSatisfied(st) {
			return false
		}
	}
	return true
}

// ExecutableSteps 计算当前相位可执行步骤集——DAG 编排的调度核心纯函数。
//
// 可执行 = 同相位 + status=pending + 全部依赖已满足 + 未被 fail-fast 门封锁（重试授权豁免）
// + 条件门放行（无 condition，或 condition 求值为 true；false/出错一律不可执行）。
// 返回按 step_order 升序（确定性派发顺序——并列根/并行分支按声明序）。
func ExecutableSteps(steps []Step, phase StepPhase) []Step {
	list, byID, byOrder := phaseSteps(steps, phase)
	closed := gateClosed(list)
	out := []Step{}
	for _, st := range list {
		if st.Status != StepPending {
			continue
		}
		if closed && !retryExempt(st) {
			continue
		}
		if !depsSatisfied(st.DependsOn, byID) {
			continue
		}
		if len(st.Condition) > 0 {
			if holds, _ := evalStepCondition(st, byOrder); !holds {
				continue
			}
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StepOrder < out[j].StepOrder })
	return out
}

// RunningCount 相位内 running 步骤数（并发上限判定用）。
func RunningCount(steps []Step, phase StepPhase) int {
	n := 0
	for _, st := range steps {
		if stepPhase(st) == phase && st.Status == StepRunning {
			n++
		}
	}
	return n
}

// ExecutableStepsWithin 在并发上限内截取可执行步骤（批次 L5f）：
// maxParallel<=0 不限；否则至多返回 maxParallel-running 个（step_order 升序优先）。
// 这是快照级软判定——跨进程/并发认领的原子兜底在仓储 MarkRunningWithCap。
func ExecutableStepsWithin(steps []Step, phase StepPhase, maxParallel int) []Step {
	out := ExecutableSteps(steps, phase)
	if maxParallel <= 0 {
		return out
	}
	capacity := maxParallel - RunningCount(steps, phase)
	if capacity <= 0 {
		return nil
	}
	if len(out) > capacity {
		out = out[:capacity]
	}
	return out
}

// PhaseTerminalState 相位终态推导（drain 完成后的纯判定）：
// 返回（是否可终态化，是否全成功）。与 ExecutableSteps 共享 fail-fast 门/条件门语义——
// 相位有未容忍失败后，依赖满足的 pending 步骤也不算"可执行"（永不再派发），
// 否则两函数语义脱节会导致失败任务永不终态化。
// 判定前先在工作副本上应用条件跳过（ApplySkips），使"条件为 false 的 pending"
// 不会被误当作被阻断步骤。allSuccess=全部步骤 success/skipped/被容忍的 failed。
func PhaseTerminalState(steps []Step, phase StepPhase) (terminal bool, allSuccess bool) {
	work := ApplySkips(steps, ResolveSkips(steps, phase))
	list, _, _ := phaseSteps(work, phase)
	for _, st := range list {
		if st.Status == StepRunning {
			return false, false
		}
	}
	if len(ExecutableSteps(work, phase)) > 0 {
		return false, false
	}
	for _, st := range list {
		if !stepSatisfied(st) {
			return true, false
		}
	}
	return true, true
}

// ToleratedFailures 相位内被 continue_on_fail 容忍的失败步骤（任务摘要/时间线如实呈现）。
func ToleratedFailures(steps []Step, phase StepPhase) []Step {
	out := []Step{}
	for _, st := range steps {
		if stepPhase(st) == phase && st.Status == StepFailed && st.ContinueOnFail {
			out = append(out, st)
		}
	}
	return out
}

// ReverseTopoOrder 逆拓扑序（回滚物化用——批次 13 v1 简化为线性链，正确性优先）。
// 输入为同相位步骤；输出为依赖关系反转后的确定性全序：
// 被依赖多的先回滚（拓扑序反转），同层按 step_order 降序保证确定性。
//
// 批次 L5d/L5e：成功步骤的依赖可能是 skipped/被容忍的 failed 步骤（不在输入成功集内）——
// 这类依赖不产生可撤销动作，对回滚序无约束，故先裁剪到输入集内再排序。
// 输入集内部的引用语义不变（旧语义下成功即依赖闭包全成功，裁剪恒等）。
func ReverseTopoOrder(steps []Step) ([]string, error) {
	inSet := map[string]bool{}
	for _, st := range steps {
		inSet[st.ID] = true
	}
	pruned := make([]Step, len(steps))
	for i, st := range steps {
		deps := make([]string, 0, len(st.DependsOn))
		for _, dep := range st.DependsOn {
			if inSet[dep] {
				deps = append(deps, dep)
			}
		}
		st.DependsOn = deps
		pruned[i] = st
	}
	steps = pruned
	refs := make([]DepRef, 0, len(steps))
	for _, st := range steps {
		refs = append(refs, DepRef{ID: st.ID, DependsOn: st.DependsOn})
	}
	if err := ValidateDAG(refs); err != nil {
		return nil, err
	}
	// Kahn 正向拓扑后整体反转。入度=依赖数。
	indegree := map[string]int{}
	dependents := map[string][]string{} // dep → 依赖它的步骤
	for _, st := range steps {
		indegree[st.ID] = len(st.DependsOn)
		for _, dep := range st.DependsOn {
			dependents[dep] = append(dependents[dep], st.ID)
		}
	}
	// 确定性：就绪集按 step_order 排序取最小。
	orderOf := map[string]int{}
	for _, st := range steps {
		orderOf[st.ID] = st.StepOrder
	}
	ready := []string{}
	for id, deg := range indegree {
		if deg == 0 {
			ready = append(ready, id)
		}
	}
	sort.Slice(ready, func(i, j int) bool { return orderOf[ready[i]] < orderOf[ready[j]] })
	topo := []string{}
	for len(ready) > 0 {
		id := ready[0]
		ready = ready[1:]
		topo = append(topo, id)
		for _, dependent := range dependents[id] {
			indegree[dependent]--
			if indegree[dependent] == 0 {
				// 插入保持有序——就绪集小（分支度低），插入排序足够。
				ready = append(ready, dependent)
				sort.Slice(ready, func(i, j int) bool { return orderOf[ready[i]] < orderOf[ready[j]] })
			}
		}
	}
	if len(topo) != len(steps) {
		return nil, fmt.Errorf("dependency graph is not a DAG (partial topo order)")
	}
	// 反转：拓扑序的逆序即回滚正确序（先执行的后回滚）。
	out := make([]string, len(topo))
	for i, id := range topo {
		out[len(topo)-1-i] = id
	}
	return out, nil
}

// SynthesizeLinearDeps legacy 桥：按声明顺序合成线性链依赖——
// 第 i 步依赖第 i-1 步，首步空依赖为根。展开层在模板无依赖声明时调用。
func SynthesizeLinearDeps(orderedIDs []string) map[string][]string {
	out := map[string][]string{}
	for i, id := range orderedIDs {
		if i == 0 {
			out[id] = []string{}
		} else {
			out[id] = []string{orderedIDs[i-1]}
		}
	}
	return out
}
