// Package execution 将 AI 证据缺口整改转执行适配到 Execution TaskService（批次 F5）。
package execution

import (
	"context"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	execapp "github.com/734965549/aiops/internal/execution/application"
	execdomain "github.com/734965549/aiops/internal/execution/domain"
)

// RemediationAdapter 缺口整改转执行的跨上下文适配器。
type RemediationAdapter struct {
	tasks *execapp.TaskService
}

func NewRemediationAdapter(tasks *execapp.TaskService) *RemediationAdapter {
	return &RemediationAdapter{tasks: tasks}
}

// CreateRemediationTask 创建 simulated 模式 custom 整改任务。
// 诚实边界（契约 §10.30）：平台无云管理面写能力，任务不自动执行真实变更——
// simulated 步骤记录人工操作跟踪，真实验证由周期探测独立完成。
// 风险 medium 起步：创建即 pending_confirm，不跳过人工确认闭环。
func (a *RemediationAdapter) CreateRemediationTask(ctx context.Context, actorUserID string, req aiapp.GapRemediationTaskRequest) (*aiapp.GapRemediationTaskResult, error) {
	if a == nil || a.tasks == nil {
		return nil, nil
	}
	out, err := a.tasks.Create(ctx, execapp.Actor{UserID: strings.TrimSpace(actorUserID)}, execapp.CreateTaskInput{
		Name:          strings.TrimSpace(req.Name),
		SourceType:    "manual",
		SourceID:      strings.TrimSpace(req.SourceID),
		OperationType: "custom",
		TargetName:    strings.TrimSpace(req.TargetName),
		Parameters:    req.Parameters,
		RiskLevel:     req.RiskLevel,
		ExecutionMode: "simulated",
	})
	if err != nil {
		return nil, err
	}
	return &aiapp.GapRemediationTaskResult{
		TaskID: out.TaskID, Status: out.Status, RiskLevel: out.RiskLevel,
	}, nil
}

// FindOpenRemediationTask 按 source_id 查找未终态整改任务（幂等去重）。
// 终态（成功/失败/取消）不阻断重建——缺口重现时允许再次发起整改（契约 §10.30）。
// ActorUserID 空串：平台内部去重查询，不走用户数据范围闸门。
func (a *RemediationAdapter) FindOpenRemediationTask(ctx context.Context, sourceID string) (string, error) {
	if a == nil || a.tasks == nil {
		return "", nil
	}
	sourceID = strings.TrimSpace(sourceID)
	if sourceID == "" {
		return "", nil
	}
	tasks, _, err := a.tasks.List(ctx, execapp.TaskListQuery{
		Page: 1, PageSize: 50,
		SourceType: string(execdomain.SourceManual),
		SourceID:   sourceID,
	})
	if err != nil {
		return "", err
	}
	for i := range tasks {
		if !execdomain.TaskStatus(tasks[i].Status).IsTerminal() {
			return tasks[i].ID, nil
		}
	}
	return "", nil
}
