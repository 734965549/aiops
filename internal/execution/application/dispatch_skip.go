package application

import (
	"context"
	"fmt"

	"github.com/734965549/aiops/internal/execution/domain"
)

// dispatch_skip.go 批次 L5e：条件步骤跳过的持久化与可观测落账。
//
// 求值是纯函数（domain.ResolveSkips），本文件只负责把决策落库+审计。
// 调用方必须持有任务级互斥（settleStepResult 已持有）——与并行分支落账同一临界区，
// 保证跳过决策基于一致快照，且不与认领簿记撕裂。
//
// 失败语义：任一跳过落账失败即返回错误（不吞）。调度门（ExecutableSteps）本身对
// "条件为 false/出错"的步骤 fail-closed，所以持久化失败只会推迟可见性、绝不会放行执行；
// 返回错误让调用方（agent 结果回传/adapter worker）重试落账，下一次落账会重新推导补齐。

// persistConditionSkips 推导并持久化条件跳过，返回应用后的步骤快照（供终态推导复用，免重读）。
func (s *DispatchService) persistConditionSkips(
	ctx context.Context, task *domain.Task, steps []domain.Step, phase domain.StepPhase,
) ([]domain.Step, error) {
	decisions := domain.ResolveSkips(steps, phase)
	if len(decisions) == 0 {
		return steps, nil
	}
	now := s.now()
	out := make([]domain.Step, len(steps))
	copy(out, steps)
	index := map[string]int{}
	for i := range out {
		index[out[i].ID] = i
	}
	for _, d := range decisions {
		i, ok := index[d.StepID]
		if !ok {
			continue
		}
		st := out[i]
		st.Status = domain.StepSkipped
		st.ErrorMessage = d.Message()
		st.Output = map[string]any{"skipped": true, "skip_reason": d.Reason}
		st.FinishedAt = &now
		st.UpdatedAt = now
		if err := s.steps.Update(ctx, &st); err != nil {
			return nil, wrapExecError(err, fmt.Sprintf("persist skipped step %d failed", d.StepOrder))
		}
		out[i] = st
		payload := map[string]any{
			"task_id": task.ID, "step_id": d.StepID, "step_order": d.StepOrder, "reason": d.Reason,
		}
		if d.Detail != "" {
			payload["detail"] = d.Detail
		}
		_ = s.audit.Record(ctx, AuditRecord{
			ResourceType: "execution", ResourceID: task.ID, Action: AuditStepSkipped, UserID: "",
			Payload: payload,
		})
	}
	return out, nil
}

// mergeMeta 合并时间线附加字段（后者覆盖前者）；不修改入参。
func mergeMeta(base, extra map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}
