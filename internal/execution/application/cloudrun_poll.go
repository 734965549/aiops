package application

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// pollSegment 轮询段：对齐 running 步骤的厂商工单状态，终态步骤走共享落账。
func (w *CloudRunWorker) pollSegment(ctx context.Context, medium *domain.ExecutionMedium) {
	log := logger.From(ctx)
	// 批次 13 步骤驱动发现：跨介体/混合任务的在途步骤按步骤介体归属被发现——
	// 任务级 medium_id 在 DAG 下仅首步展示值，不能作为轮询定位依据。
	tasks, err := w.adapterTasks.FindTasksWithStepsOnMedium(ctx, medium.MediumID, domain.StepRunning, w.pollLimit)
	if err != nil {
		log.Warn("cloudrun list running tasks failed", logger.String("medium_id", medium.MediumID), logger.Error(err))
		return
	}
	for i := range tasks {
		if ctx.Err() != nil {
			return
		}
		w.pollTask(ctx, medium, &tasks[i])
	}
}

func (w *CloudRunWorker) pollTask(ctx context.Context, medium *domain.ExecutionMedium, task *domain.Task) {
	log := logger.From(ctx)
	steps, err := w.dispatch.steps.ListByTaskID(ctx, task.ID)
	if err != nil {
		log.Warn("cloudrun poll list steps failed", logger.String("task_id", task.ID), logger.Error(err))
		return
	}
	for i := range steps {
		step := steps[i]
		if step.Status != domain.StepRunning {
			continue
		}
		// 批次 13：混合任务运行中步骤可能分属他介体——只用本介体凭据轮询本介体步骤。
		if step.MediumID != medium.MediumID {
			continue
		}
		ve := vendorExecutionOf(step.Output)
		if ve.executeUUID == "" {
			// running 步骤无厂商追踪信息=状态腐败（submit 同事务写入，正常不存在），人工排查。
			log.Warn("cloudrun running step missing vendor execution", logger.String("step_id", step.ID))
			continue
		}
		w.pollStep(ctx, medium, task, &step, ve)
	}
}

type vendorExecutionInfo struct {
	executeUUID string
	instanceID  string
	region      string
	timeoutSec  int
	attempts    int
	submittedAt time.Time
}

func (w *CloudRunWorker) pollStep(ctx context.Context, medium *domain.ExecutionMedium, task *domain.Task, step *domain.Step, ve vendorExecutionInfo) {
	log := logger.From(ctx)
	cred, err := w.creds.ResolveHuaweiCloud(ctx, medium.IntegrationAccountID)
	if err != nil {
		log.Warn("cloudrun poll resolve credential failed", logger.String("task_id", task.ID), logger.Error(err))
		return
	}
	budget := time.Duration(ve.timeoutSec*2+300) * time.Second
	expired := !ve.submittedAt.IsZero() && w.now().Sub(ve.submittedAt) > budget

	order, err := w.coc.GetScriptOrder(ctx, cred, ve.region, ve.executeUUID)
	if err != nil {
		// 轮询 API 失败默认跳过下 tick 重试；超兜底预算则判失败收敛（防永久悬挂）。
		if expired {
			w.settleCloudRunResult(ctx, task, step, ve, false, "huawei coc status polling repeatedly failed beyond timeout budget", nil)
		}
		return
	}
	switch order.Status {
	case CloudRunStatusFinished:
		inst, instErr := w.coc.GetInstanceResult(ctx, cred, ve.region, ve.executeUUID)
		if instErr != nil {
			if expired {
				w.settleCloudRunResult(ctx, task, step, ve, false, "huawei coc instance result unavailable beyond timeout budget", nil)
			}
			return
		}
		success := inst.Status == CloudRunStatusFinished
		summary := summarizeInstanceMessage(inst, order.Status)
		w.settleCloudRunResult(ctx, task, step, ve, success, summary, &inst)
	case CloudRunStatusAbnormal, CloudRunStatusCanceled, CloudRunStatusPaused:
		inst, instErr := w.coc.GetInstanceResult(ctx, cred, ve.region, ve.executeUUID)
		var instPtr *CloudRunInstanceResult
		summary := fmt.Sprintf("huawei coc order terminal status %s", order.Status)
		if instErr == nil {
			instPtr = &inst
			if strings.TrimSpace(inst.Message) != "" {
				summary = fmt.Sprintf("coc %s: %s", order.Status, truncateLog(inst.Message, 200))
			}
		}
		w.settleCloudRunResult(ctx, task, step, ve, false, summary, instPtr)
	case CloudRunStatusReady, CloudRunStatusProcessing:
		if expired {
			w.settleCloudRunResult(ctx, task, step, ve, false,
				fmt.Sprintf("huawei coc order stuck in %s beyond timeout budget", order.Status), nil)
		}
	default:
		log.Warn("cloudrun unknown order status", logger.String("status", order.Status), logger.String("execute_uuid", ve.executeUUID))
	}
}

// settleCloudRunResult 把厂商终态映射为平台步骤结果并走共享落账（终态推导/钩子与 agent 路径一致）。
func (w *CloudRunWorker) settleCloudRunResult(ctx context.Context, task *domain.Task, step *domain.Step, ve vendorExecutionInfo, success bool, summary string, inst *CloudRunInstanceResult) {
	output := cloneMap(step.Output)
	vendor := map[string]any{}
	if raw, ok := output["vendor_execution"].(map[string]any); ok {
		for k, v := range raw {
			vendor[k] = v
		}
	}
	if inst != nil {
		vendor["instance_status"] = inst.Status
		vendor["execute_costs"] = inst.ExecuteCosts
		vendor["message"] = truncateLog(inst.Message, 64*1024)
	}
	output["vendor_execution"] = vendor
	output["result_summary"] = summary

	freshTask, err := w.dispatch.tasks.GetByID(ctx, task.ID)
	if err != nil {
		logger.From(ctx).Warn("cloudrun settle reload task failed", logger.String("task_id", task.ID), logger.Error(err))
		return
	}
	if freshTask.Status.IsTerminal() {
		return
	}
	_, settleErr := w.dispatch.settleStepResult(ctx, freshTask, step, stepSettlement{
		success:       success,
		output:        output,
		errorMessage:  summary,
		resultSummary: summary,
		actorLabel:    "cloudrun-worker",
		timelineMeta: map[string]any{
			"execute_uuid": ve.executeUUID,
			"instance_id":  ve.instanceID,
			"adapter":      "huawei_coc",
		},
	})
	if settleErr != nil {
		logger.From(ctx).Warn("cloudrun settle step result failed", logger.String("step_id", step.ID), logger.Error(settleErr))
		return
	}
	if w.audit != nil {
		_ = w.audit.Record(ctx, AuditRecord{
			ResourceType: "execution", ResourceID: task.ID, Action: AuditCloudRunResult, UserID: "",
			Payload: map[string]any{
				"step_id": step.ID, "adapter": "huawei_coc", "execute_uuid": ve.executeUUID,
				"success": success,
			},
		})
	}
}
