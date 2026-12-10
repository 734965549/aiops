package domain

import (
	"fmt"
	"sort"
)

// dag.go 批次 13：跨介体 DAG 编排的依赖图纯逻辑。
//
// 语义定稿（计划文件登记）：
//   - 依赖满足：被依赖步骤 status=success 才算满足；failed/cancelled/从未运行
//     的依赖使下游永远不可执行（fail 语义沿失败链自然传播，无需显式标记）。
//   - fail-fast 门：相位内任一步骤 failed → 该相位不再产生可执行步骤
//     （在途并行分支跑完，drain 语义见 settleStepResult）。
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

// ExecutableSteps 计算当前相位可执行步骤集——DAG 编排的调度核心纯函数。
//
// 可执行 = 同相位 + status=pending + 全部依赖已 success + 相位内无 failed（fail-fast 门）。
// 返回按 step_order 升序（确定性派发顺序——并列根/并行分支按声明序）。
func ExecutableSteps(steps []Step, phase StepPhase) []Step {
	statusOf := map[string]StepStatus{}
	phaseFailed := false
	for _, st := range steps {
		if stepPhase(st) != phase {
			continue
		}
		statusOf[st.ID] = st.Status
		if st.Status == StepFailed {
			phaseFailed = true
		}
	}
	if phaseFailed {
		return nil
	}
	out := []Step{}
	for _, st := range steps {
		if stepPhase(st) != phase || st.Status != StepPending {
			continue
		}
		if depsSatisfied(st.DependsOn, statusOf) {
			out = append(out, st)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StepOrder < out[j].StepOrder })
	return out
}

// depsSatisfied 全部依赖 success 才算满足；缺失引用（数据完整性损坏）按不满足计——
// fail-closed 方向，宁可阻塞不可放行。
func depsSatisfied(deps []string, statusOf map[string]StepStatus) bool {
	for _, dep := range deps {
		if statusOf[dep] != StepSuccess {
			return false
		}
	}
	return true
}

// PhaseTerminalState 相位终态推导（drain 完成后的纯判定）：
// 返回（是否可终态化，是否全成功）。与 ExecutableSteps 共享 fail-fast 门语义——
// 相位有失败后，依赖满足的 pending 步骤也不算"可执行"（永不再派发），
// 否则两函数语义脱节会导致失败任务永不终态化。
func PhaseTerminalState(steps []Step, phase StepPhase) (terminal bool, allSuccess bool) {
	anyRunning := false
	allDone := true
	anyFailedOrBlocked := false
	phaseFailed := false
	statusOf := map[string]StepStatus{}
	for _, st := range steps {
		if stepPhase(st) != phase {
			continue
		}
		statusOf[st.ID] = st.Status
		if st.Status == StepFailed {
			phaseFailed = true
		}
	}
	for _, st := range steps {
		if stepPhase(st) != phase {
			continue
		}
		switch st.Status {
		case StepRunning:
			anyRunning = true
		case StepSuccess:
		case StepFailed:
			anyFailedOrBlocked = true
		default:
			// pending：无相位失败且依赖满足=可执行（编排继续非终态）；
			// 其余（依赖未满足被阻断/相位已失败永不再派发）终态信号归 failed 侧。
			allDone = false
			if !phaseFailed && depsSatisfied(st.DependsOn, statusOf) {
				return false, false
			}
			anyFailedOrBlocked = true
		}
	}
	if anyRunning {
		return false, false
	}
	return true, allDone && !anyFailedOrBlocked
}

// ReverseTopoOrder 逆拓扑序（回滚物化用——批次 13 v1 简化为线性链，正确性优先）。
// 输入为同相位步骤；输出为依赖关系反转后的确定性全序：
// 被依赖多的先回滚（拓扑序反转），同层按 step_order 降序保证确定性。
func ReverseTopoOrder(steps []Step) ([]string, error) {
	refs := make([]DepRef, 0, len(steps))
	byID := map[string]Step{}
	for _, st := range steps {
		refs = append(refs, DepRef{ID: st.ID, DependsOn: st.DependsOn})
		byID[st.ID] = st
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
