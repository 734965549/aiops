package application

import (
	"fmt"

	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/stepcond"
)

// runbook_condition.go 批次 L5e：展开期条件表达式复核。
// 语法与引用规则单一实现在 pkg/stepcond（runbook 写入期与本处共用，不镜像）；
// 本函数只补"引用必须是本步骤传递祖先"的图规则——祖先步骤在本步骤依赖满足时必已完成，
// 求值才有确定的输入；引用非祖先（并行分支/后继/自身）的条件在运行期可能读到未完成步骤。

// validateStepConditions 校验全部带条件步骤：语法合法 + 只引用传递祖先。
// depOrders 为 step_order → 依赖 step_order 集（synthesizeStepDependencies 产物）。
func validateStepConditions(resolved []resolvedStep, depOrders map[int][]int) error {
	for _, r := range resolved {
		if len(r.step.Condition) == 0 {
			continue
		}
		node, err := stepcond.Parse(r.step.Condition)
		if err != nil {
			return apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("step %d condition invalid: %v", r.step.StepOrder, err))
		}
		ancestors := transitiveAncestors(r.step.StepOrder, depOrders)
		for _, ref := range node.Refs() {
			if !ancestors[ref] {
				return apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf(
					"step %d condition references step %d which is not one of its dependency ancestors", r.step.StepOrder, ref))
			}
		}
	}
	return nil
}

// transitiveAncestors 步骤 order 的传递依赖集（不含自身）。
func transitiveAncestors(order int, depOrders map[int][]int) map[int]bool {
	seen := map[int]bool{}
	var walk func(o int)
	walk = func(o int) {
		for _, dep := range depOrders[o] {
			if seen[dep] {
				continue
			}
			seen[dep] = true
			walk(dep)
		}
	}
	walk(order)
	return seen
}

// cloneMapOrNil 浅拷贝；空/nil 返回 nil（条件缺省不写入空对象噪声）。
func cloneMapOrNil(m map[string]any) map[string]any {
	if len(m) == 0 {
		return nil
	}
	return cloneMap(m)
}
