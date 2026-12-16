package domain

import (
	"fmt"
	"sort"

	"github.com/734965549/aiops/pkg/stepcond"
)

// dag_skip.go 批次 L5e：条件步骤的跳过推导纯函数。
//
// 条件表达式只影响调度（步骤是否执行），永不进入命令构造；
// 求值 false 或求值错误都使步骤 skipped——错误不静默：原因（含 eval_error 细节）
// 随决策落入步骤 error_message 与审计，由调用方持久化。

// 跳过原因码（步骤 output.skip_reason 与审计 payload 共用）。
const (
	SkipReasonConditionFalse   = "condition_false"
	SkipReasonEvalError        = "eval_error"
	SkipReasonInvalidCondition = "invalid_condition"
)

// SkipDecision 单步骤跳过决策。
type SkipDecision struct {
	StepID    string
	StepOrder int
	Reason    string
	Detail    string
}

// Message 步骤 error_message 文案（人读，含原因码）。
func (d SkipDecision) Message() string {
	switch d.Reason {
	case SkipReasonEvalError:
		return fmt.Sprintf("skipped: condition eval_error: %s", d.Detail)
	case SkipReasonInvalidCondition:
		return fmt.Sprintf("skipped: invalid condition: %s", d.Detail)
	default:
		return "skipped: condition not met"
	}
}

// evalStepCondition 解析并求值步骤条件；被引用步骤按 step_order 在同相位内解析。
func evalStepCondition(st Step, byOrder map[int]Step) (bool, error) {
	node, err := stepcond.Parse(st.Condition)
	if err != nil {
		return false, fmt.Errorf("invalid condition: %w", err)
	}
	return stepcond.Eval(node, func(order int) (stepcond.StepView, bool) {
		ref, ok := byOrder[order]
		if !ok {
			return stepcond.StepView{}, false
		}
		return stepcond.StepView{Status: string(ref.Status), Output: ref.Output}, true
	})
}

// ResolveSkips 推导应置 skipped 的步骤（纯函数，不修改入参）。
//
// 评估范围：同相位 pending、带 condition、依赖全部满足、且未被 fail-fast 门封锁
// （重试授权豁免）的步骤——即"若无条件本可执行"的步骤。条件 false/求值出错 → skipped。
// 不动点迭代实现级联：被跳过步骤计为依赖已满足并使其下游进入评估；
// 引用 skipped 步骤 output 的条件按缺席恒 false（stepcond 语义）而级联跳过。
// 决策按 step_order 升序、轮次内稳定。
func ResolveSkips(steps []Step, phase StepPhase) []SkipDecision {
	work := make([]Step, len(steps))
	copy(work, steps)
	var out []SkipDecision
	for {
		list, byID, byOrder := phaseSteps(work, phase)
		closed := gateClosed(list)
		sort.Slice(list, func(i, j int) bool { return list[i].StepOrder < list[j].StepOrder })
		progressed := false
		for _, st := range list {
			if st.Status != StepPending || len(st.Condition) == 0 {
				continue
			}
			if closed && !retryExempt(st) {
				continue
			}
			if !depsSatisfied(st.DependsOn, byID) {
				continue
			}
			holds, err := evalStepCondition(st, byOrder)
			if err == nil && holds {
				continue
			}
			decision := SkipDecision{StepID: st.ID, StepOrder: st.StepOrder, Reason: SkipReasonConditionFalse}
			if err != nil {
				decision.Reason, decision.Detail = SkipReasonEvalError, err.Error()
				if _, perr := stepcond.Parse(st.Condition); perr != nil {
					decision.Reason = SkipReasonInvalidCondition
				}
			}
			out = append(out, decision)
			for i := range work {
				if work[i].ID == st.ID {
					work[i].Status = StepSkipped
					work[i].Output = nil
				}
			}
			progressed = true
			// 同一轮内状态已变更：重新取快照继续下一轮，保证级联求值基于最新状态。
			break
		}
		if !progressed {
			return out
		}
	}
}

// ApplySkips 返回应用决策后的步骤副本（status=skipped、output 清空；不修改入参）。
func ApplySkips(steps []Step, decisions []SkipDecision) []Step {
	out := make([]Step, len(steps))
	copy(out, steps)
	if len(decisions) == 0 {
		return out
	}
	skipped := map[string]SkipDecision{}
	for _, d := range decisions {
		skipped[d.StepID] = d
	}
	for i := range out {
		if d, ok := skipped[out[i].ID]; ok {
			out[i].Status = StepSkipped
			out[i].Output = nil
			out[i].ErrorMessage = d.Message()
		}
	}
	return out
}
