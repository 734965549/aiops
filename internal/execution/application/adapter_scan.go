package application

import (
	"context"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// adapter_scan.go 批次 13：adapter worker 共享的 DAG 感知派单扫描。
//
// 取代三 worker 各自实现的单步骤扫描段，统一两处关键正确性演进：
//   - 步骤驱动发现：跨介体/混合任务的 adapter 分支可被本介体发现
//     （任务级 medium_id 在 DAG 下仅是首步展示值）；
//   - 依赖门控：domain.ExecutableSteps 取代 selectExecutableStep——
//     被阻塞步骤（依赖未满足/fail-fast 门）绝不派发；
//   - 并行派发：废除"任务无 running 步骤"防重提不变量（DAG 并行合法），
//     步骤级 MarkRunningCAS+worker inflight 才是去重命门。

// scanAdapterExecutableSteps 扫描本介体可执行任务并逐可执行步骤回调 launch。
// launch 在 CAS 认领成功后调用——步骤所有权已排他，回调内验证失败应走
// failStepPermanent 终态落账而非放弃（放弃会留置 running 孤儿由 sweep 收敛）。
// 单 tick 内同任务的多个并行分支都会被派发（DAG 并行语义）；
// 并行宽度由模板作者控制，worker 不设额外限流（契约登记）。
func scanAdapterExecutableSteps(
	ctx context.Context,
	tasks domain.AdapterDispatchRepository,
	steps domain.StepRepository,
	medium *domain.ExecutionMedium,
	now func() time.Time,
	launch func(task *domain.Task, step domain.Step),
) {
	log := logger.From(ctx)
	candidates, err := tasks.FindTasksWithStepsOnMedium(ctx, medium.MediumID, domain.StepPending, 20)
	if err != nil {
		log.Warn("adapter scan find dispatchable tasks failed",
			logger.String("medium_id", medium.MediumID), logger.Error(err))
		return
	}
	for i := range candidates {
		task := &candidates[i]
		if !domain.CanExecute(task.Status) && task.Status != domain.StatusRunning &&
			task.Status != domain.StatusRollbackRunning {
			continue
		}
		stepRows, err := steps.ListByTaskID(ctx, task.ID)
		if err != nil {
			log.Warn("adapter scan list steps failed", logger.String("task_id", task.ID), logger.Error(err))
			continue
		}
		phase := domain.StepPhaseForward
		if task.Status == domain.StatusRollbackRunning {
			phase = domain.StepPhaseRollback
		}
		for _, st := range domain.ExecutableSteps(stepRows, phase) {
			if st.MediumID != medium.MediumID {
				continue
			}
			// CAS 认领=所有权串行点：落败表示他 worker/agent/重复 tick 先得，跳过。
			claimed, err := steps.MarkRunningCAS(ctx, st.ID, now())
			if err != nil {
				log.Warn("adapter scan claim step failed", logger.String("step_id", st.ID), logger.Error(err))
				continue
			}
			if !claimed {
				continue
			}
			launch(task, st)
		}
	}
}
