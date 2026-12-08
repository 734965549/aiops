// Package execution 适配 Change 执行任务创建端口到 Execution TaskService（批次 W4c）。
package execution

import (
	"context"

	"github.com/734965549/aiops/internal/change/application"
	execapp "github.com/734965549/aiops/internal/execution/application"
)

type Adapter struct {
	tasks *execapp.TaskService
}

func NewAdapter(tasks *execapp.TaskService) *Adapter {
	return &Adapter{tasks: tasks}
}

// CreateTask 发布步骤执行任务：source_type=change 留痕追溯；
// 风险等级继承变更——high/critical 在执行侧强制 pending_confirm（执行闭环不被绕过）。
func (a *Adapter) CreateTask(ctx context.Context, actor application.Actor, req application.CreateExecTaskRequest) (*application.CreateExecTaskResult, error) {
	if a == nil || a.tasks == nil {
		return nil, nil
	}
	out, err := a.tasks.Create(ctx, execapp.Actor{UserID: actor.UserID, DisplayName: actor.DisplayName}, execapp.CreateTaskInput{
		Name: req.Name, SourceType: req.SourceType, SourceID: req.SourceID,
		TargetType: req.TargetType, TargetID: req.TargetID, TargetName: req.TargetName,
		RunbookTemplateID: req.RunbookTemplateID,
		RiskLevel:         req.RiskLevel,
		ExecutionMode:     "agent",
		RollbackPlan:      map[string]any{"description": "回滚方案见变更单"},
	})
	if err != nil {
		return nil, err
	}
	return &application.CreateExecTaskResult{TaskID: out.TaskID, Status: out.Status}, nil
}
