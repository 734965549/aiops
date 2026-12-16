package application

import (
	"fmt"
	"sort"

	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/stepcond"
)

// template_orchestration.go 批次 L5d/L5e/L5f：模板编排控制声明的写入期校验。
// 写入期 fail-fast：非法声明在作者保存模板时就被拒绝，而不是等到创建执行任务才暴露。
// 条件语法单一实现在 pkg/stepcond（与 execution 运行期共用，不镜像）。

// MaxParallelLimit 任务级并发度上限的合法最大值（防止声明形同无限又绕过 0=不限 的显式语义）。
const MaxParallelLimit = 32

func validateMaxParallel(n int) error {
	if n < 0 || n > MaxParallelLimit {
		return apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("max_parallel must be between 0 and %d (0 = unlimited)", MaxParallelLimit))
	}
	return nil
}

// validateStepConditions 校验全部带条件步骤：语法合法 + 只引用本步骤的传递依赖祖先。
// 祖先判定与展开层 synthesizeStepDependencies 同口径：模板无任何依赖声明时按 step_order
// 合成线性链（祖先=全部更小序步骤）；有声明时按声明的依赖图。
// 引用祖先才保证求值时被引用步骤已完成——并行分支/后继/自身的引用会读到未完成的步骤。
func validateStepConditions(inputs []CreateStepInput) error {
	depsOf := effectiveDependencies(inputs)
	for _, in := range inputs {
		if len(in.Condition) == 0 {
			continue
		}
		node, err := stepcond.Parse(in.Condition)
		if err != nil {
			return apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("step %d condition invalid: %v", in.StepOrder, err))
		}
		ancestors := map[int]bool{}
		var walk func(o int)
		walk = func(o int) {
			for _, dep := range depsOf[o] {
				if !ancestors[dep] {
					ancestors[dep] = true
					walk(dep)
				}
			}
		}
		walk(in.StepOrder)
		for _, ref := range node.Refs() {
			if !ancestors[ref] {
				return apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf(
					"step %d condition references step %d which is not one of its dependency ancestors", in.StepOrder, ref))
			}
		}
	}
	return nil
}

// effectiveDependencies 生效依赖图（step_order → 依赖 step_order 集）。
func effectiveDependencies(inputs []CreateStepInput) map[int][]int {
	anyDeclared := false
	for _, in := range inputs {
		if len(in.DependsOn) > 0 {
			anyDeclared = true
			break
		}
	}
	out := map[int][]int{}
	if anyDeclared {
		for _, in := range inputs {
			out[in.StepOrder] = in.DependsOn
		}
		return out
	}
	orders := make([]int, 0, len(inputs))
	for _, in := range inputs {
		orders = append(orders, in.StepOrder)
	}
	sort.Ints(orders)
	for i, o := range orders {
		if i == 0 {
			out[o] = nil
		} else {
			out[o] = []int{orders[i-1]}
		}
	}
	return out
}
