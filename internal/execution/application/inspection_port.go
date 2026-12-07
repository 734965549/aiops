package application

import (
	"context"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// InspectionResultWriter 回写巡检建议的执行终态。
// source_type=inspection 的任务完成时调用，闭环 Recommendation -> Task -> 执行结果。
// 由 inspection 上下文实现并在装配层注入；nil 时跳过回写（与历史行为一致）。
type InspectionResultWriter interface {
	// RecordExecutionFinished 回写执行终态。recommendationID 为 task.SourceID，
	// status 为任务终态（success/failed），finishedAt 为完成时间（UTC）。
	RecordExecutionFinished(ctx context.Context, recommendationID, taskID, status string, finishedAt time.Time) error
}

// writebackInspectionResult 在 source_type=inspection 任务完成时回写巡检建议终态。
// best-effort：回写失败不影响已完成的执行结果，仅记 warn 日志。
func writebackInspectionResult(ctx context.Context, w InspectionResultWriter, task *domain.Task) {
	if w == nil || task == nil {
		return
	}
	if task.SourceType != domain.SourceInspection || task.SourceID == "" {
		return
	}
	finishedAt := time.Now().UTC()
	if task.FinishedAt != nil {
		finishedAt = *task.FinishedAt
	}
	if err := w.RecordExecutionFinished(ctx, task.SourceID, task.ID, string(task.Status), finishedAt); err != nil {
		logger.From(ctx).Warn("inspection execution result writeback failed",
			logger.String("task_id", task.ID), logger.String("recommendation_id", task.SourceID),
			logger.Error(err))
	}
}

// SetInspectionResultWriter 注入巡检建议执行终态回写端口（装配层接线）。
func (s *TaskService) SetInspectionResultWriter(w InspectionResultWriter) {
	if s == nil {
		return
	}
	s.inspectionWriter = w
}

// SetFinishHook 注入执行终态事件出口（装配层接线）；nil 时跳过。
func (s *TaskService) SetFinishHook(hook ExecutionFinishHook) {
	if s == nil {
		return
	}
	s.finishHook = hook
}
