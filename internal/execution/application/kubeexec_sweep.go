package application

import (
	"context"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// kubeexec_sweep.go 批次 11：崩溃收敛扫描。
//
// 问题域：API 崩溃/重启即执行 goroutine 蒸发，步骤滞留 running 而 k8s 侧
// 命令可能仍在 pod 内运行（孤儿执行——输出永不可回收，如实登记）。
// 收敛语义：running 步骤的 started_at 超 timeout*2+300s 预算即判失败；
// 正在本 worker 在途执行的步骤（inflight）跳过——预算只对蒸发场景生效。

// sweepSegment 扫描介质下 running adapter 任务的滞留 running 步骤并判失败收敛。
func (w *KubeExecWorker) sweepSegment(ctx context.Context, medium *domain.ExecutionMedium) {
	log := logger.From(ctx)
	// 批次 13 步骤驱动发现——混合任务孤儿步骤按步骤介体归属收敛。
	tasks, err := w.adapterTasks.FindTasksWithStepsOnMedium(ctx, medium.MediumID, domain.StepRunning, 50)
	if err != nil {
		log.Warn("kubeexec sweep list running tasks failed", logger.String("medium_id", medium.MediumID), logger.Error(err))
		return
	}
	for i := range tasks {
		if ctx.Err() != nil {
			return
		}
		w.sweepTask(ctx, &tasks[i], medium)
	}
}

func (w *KubeExecWorker) sweepTask(ctx context.Context, task *domain.Task, medium *domain.ExecutionMedium) {
	log := logger.From(ctx)
	steps, err := w.dispatch.steps.ListByTaskID(ctx, task.ID)
	if err != nil {
		log.Warn("kubeexec sweep list steps failed", logger.String("task_id", task.ID), logger.Error(err))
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
			continue // 本 worker 在途执行——预算不适用
		}
		timeoutSec := kubeexecTimeoutOf(step.Output)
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
		msg := "k8s exec orphaned beyond timeout budget (api restart/crash semantics; command may still run in pod)"
		in := stepSettlement{
			success: false, output: output, errorMessage: msg, resultSummary: msg,
			actorLabel: "kubeexec-worker", timelineMeta: map[string]any{"vendor": "k8s_exec", "swept": true},
		}
		if _, err := w.dispatch.settleStepResult(ctx, task, &step, in); err != nil {
			log.Warn("kubeexec sweep settle failed", logger.String("step_id", step.ID), logger.Error(err))
		}
	}
}

func kubeexecTimeoutOf(output map[string]any) int {
	if output == nil {
		return 600
	}
	raw, ok := output["vendor_execution"].(map[string]any)
	if !ok {
		return 600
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
	return 600
}
