// Package execution 实现执行终态钩子的通知订阅器（波次 2：全局配置绑定）。
// 方向：notification 实现 execution 定义的端口，不允许反向依赖。
package execution

import (
	"context"
	"fmt"

	execdomain "github.com/734965549/aiops/internal/execution/domain"
	notifapp "github.com/734965549/aiops/internal/notification/application"
	"github.com/734965549/aiops/internal/notification/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// SourceTypeExecutionFinished 执行终态事件 source_type（契约 §4）。
const SourceTypeExecutionFinished = "execution_finished"

// SendPort 通知发送端口（由 notifapp.Service 满足，测试可 fake）。
type SendPort interface {
	Send(ctx context.Context, cmd notifapp.SendCommand) (*domain.Message, error)
}

// FinishNotifier 执行终态通知订阅器。
//
// 噪音语义：执行任务全部经人工确认链创建，天然低频，逐终态一封不做额外合并；
// dry-run 与真实执行同样通知（终态本身即事实，模式在内容中可见）。
type FinishNotifier struct {
	sender     SendPort
	channelID  string
	templateID string
}

// NewFinishNotifier 构造订阅器；channelID 为空时全部事件静默跳过。
func NewFinishNotifier(sender SendPort, channelID, templateID string) *FinishNotifier {
	return &FinishNotifier{sender: sender, channelID: channelID, templateID: templateID}
}

// Enabled 是否绑定通道。
func (n *FinishNotifier) Enabled() bool {
	return n != nil && n.channelID != ""
}

// OnExecutionFinished 实现 execapp.ExecutionFinishHook。
func (n *FinishNotifier) OnExecutionFinished(ctx context.Context, task *execdomain.Task) {
	if !n.Enabled() || task == nil {
		return
	}
	vars := map[string]string{
		"execution_id": task.ID, "task_name": task.Name, "operation_type": string(task.OperationType),
		"status": string(task.Status), "risk_level": string(task.RiskLevel),
		"environment": task.Environment, "target_name": task.TargetName,
		"execution_mode": string(task.ExecutionMode),
	}
	content := fmt.Sprintf("操作 %s｜目标 %s｜环境 %s｜模式 %s",
		task.OperationType, emptyDash(task.TargetName), emptyDash(task.Environment), task.ExecutionMode)
	_, err := n.sender.Send(ctx, notifapp.SendCommand{
		ChannelID: n.channelID, TemplateID: n.templateID, Vars: vars,
		Title:   fmt.Sprintf("执行完成：%s（%s）", emptyDash(task.Name), task.Status),
		Content: content,
		SourceType: SourceTypeExecutionFinished, SourceID: task.ID,
	})
	if err != nil {
		logger.From(ctx).Warn("execution finish notification send failed",
			logger.String("task_id", task.ID), logger.Error(err))
	}
}

func emptyDash(v string) string {
	if v == "" {
		return "-"
	}
	return v
}
