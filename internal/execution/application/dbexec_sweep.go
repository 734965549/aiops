package application

import (
	"context"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// dbexec_sweep.go 批次 12：崩溃收敛扫描（与 kubeexec 同语义）。
//
// 差异点：数据库侧查询有 statement_timeout/max_execution_time backstop——
// 孤儿查询最坏活到会话超时自杀，不会无限悬挂；但平台侧行输出已不可回收，
// 步骤仍按预算判失败如实收敛。

// sweepSegment 扫描介质下 running adapter 任务的滞留 running 步骤并判失败收敛。
func (w *DBExecWorker) sweepSegment(ctx context.Context, medium *domain.ExecutionMedium) {
	log := logger.From(ctx)
	// 批次 13 步骤驱动发现——混合任务孤儿步骤按步骤介体归属收敛。
	tasks, err := w.adapterTasks.FindTasksWithStepsOnMedium(ctx, medium.MediumID, domain.StepRunning, 50)
	if err != nil {
		log.Warn("dbexec sweep list running tasks failed", logger.String("medium_id", medium.MediumID), logger.Error(err))
		return
	}
	for i := range tasks {
		if ctx.Err() != nil {
			return
		}
		w.sweepTask(ctx, &tasks[i], medium)
	}
}

func (w *DBExecWorker) sweepTask(ctx context.Context, task *domain.Task, medium *domain.ExecutionMedium) {
	log := logger.From(ctx)
	steps, err := w.dispatch.steps.ListByTaskID(ctx, task.ID)
	if err != nil {
		log.Warn("dbexec sweep list steps failed", logger.String("task_id", task.ID), logger.Error(err))
		return
	}
	for i := range steps {
		step := steps[i]
		if step.Status != domain.StepRunning {
			continue
		}
		if step.MediumID != medium.MediumID {
			continue // 混合任务他介体步骤由各自 worker 收敛（批次 13）
		}
		w.mu.Lock()
		inflight := w.inflight[step.ID]
		w.mu.Unlock()
		if inflight {
			continue
		}
		timeoutSec := dbexecTimeoutOf(step.Output)
		budget := time.Duration(timeoutSec*2+300) * time.Second
		if step.StartedAt == nil || w.now().Sub(*step.StartedAt) <= budget {
			continue
		}
		output := cloneMap(step.Output)
		vendor := map[string]any{}
		if raw, ok := output["vendor_execution"].(map[string]any); ok {
			for k, v := range raw {
				vendor[k] = v
			}
		}
		vendor["swept"] = true
		output["vendor_execution"] = vendor
		msg := "db exec orphaned beyond timeout budget (api restart/crash semantics; server-side query bounded by session timeout backstop)"
		in := stepSettlement{
			success: false, output: output, errorMessage: msg, resultSummary: msg,
			actorLabel: "dbexec-worker", timelineMeta: map[string]any{"vendor": "db_exec", "swept": true},
		}
		if _, err := w.dispatch.settleStepResult(ctx, task, &step, in); err != nil {
			log.Warn("dbexec sweep settle failed", logger.String("step_id", step.ID), logger.Error(err))
		}
	}
}

func dbexecTimeoutOf(output map[string]any) int {
	if output == nil {
		return 300
	}
	raw, ok := output["vendor_execution"].(map[string]any)
	if !ok {
		return 300
	}
	switch v := raw["timeout_sec"].(type) {
	case float64:
		if int(v) > 0 {
			return int(v)
		}
	case int:
		if v > 0 {
			return v
		}
	}
	return 300
}
