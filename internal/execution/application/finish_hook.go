package application

import (
	"context"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/734965549/aiops/pkg/metrics"
)

// ExecutionFinishHook 执行终态后置钩子（波次 2：通知订阅等横切关注）。
// 与 InspectionResultWriter 的区别：后者是巡检上下文的业务回写，本接口是
// 通用终态事件出口。实现必须 best-effort——错误/恐慌不影响已完成的执行结果。
type ExecutionFinishHook interface {
	OnExecutionFinished(ctx context.Context, task *domain.Task)
}

// notifyExecutionFinished best-effort 触发终态钩子；panic 隔离，失败只写日志。
// 批次 6：终态指标上报置于钩子 nil 检查之前——与钩子是否装配无关，保证计量完整。
func notifyExecutionFinished(ctx context.Context, hook ExecutionFinishHook, task *domain.Task) {
	if task != nil {
		metrics.ReportExecutionTerminal(string(task.Status))
	}
	if hook == nil || task == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			logger.From(ctx).Error("execution finish hook panicked",
				logger.String("task_id", task.ID), logger.Any("panic", r))
		}
	}()
	hook.OnExecutionFinished(ctx, task)
}
