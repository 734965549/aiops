package application

import (
	"context"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
)

// step_claim.go 批次 L5f：agent lease 与 adapter 扫描共享的"相位推导 + 带并发上限认领"。
// 调度门（domain.ExecutableStepsWithin）是快照级软判定，这里的认领是原子兜底：
// 并发度上限由仓储在任务行锁内计数+置位，跨 agent/worker/进程都不会超发。

// taskStepPhase 任务当前可调度的步骤相位：回滚运行态调度回滚步骤，其余调度正向步骤。
func taskStepPhase(task *domain.Task) domain.StepPhase {
	if task != nil && task.Status == domain.StatusRollbackRunning {
		return domain.StepPhaseRollback
	}
	return domain.StepPhaseForward
}

// claimStep 认领步骤：任务声明了并发上限走带上限 CAS，否则退化为纯 CAS（历史行为）。
// 返回 false 同时覆盖"他人已认领"与"并发度已满"，调用方一律视作认领落败。
func claimStep(ctx context.Context, steps domain.StepRepository, task *domain.Task, stepID string, now time.Time) (bool, error) {
	if task != nil && task.MaxParallel > 0 {
		return steps.MarkRunningWithCap(ctx, task.ID, taskStepPhase(task), stepID, now, task.MaxParallel)
	}
	return steps.MarkRunningCAS(ctx, stepID, now)
}
