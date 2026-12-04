package application

import (
	"context"

	"github.com/734965549/aiops/pkg/logger"
)

// AlertContext 创建任务时从告警读取的快照。
type AlertContext struct {
	ID              string
	Name            string
	Status          string
	Environment     string
	ApplicationID   string
	ApplicationName string
	ResourceID      string
	ResourceType    string
	ResourceName    string
	Labels          map[string]string
	Annotations     map[string]string
}

// AlertReader 读取告警上下文。
type AlertReader interface {
	GetForExecution(ctx context.Context, alertID string) (*AlertContext, error)
}

// AlertTimelineWriter 回写告警时间线（§7）。
type AlertTimelineWriter interface {
	RecordExecutionCreated(ctx context.Context, alertID string, actor Actor, taskID string, payload map[string]any) error
	RecordExecutionStarted(ctx context.Context, alertID string, actor Actor, taskID string, payload map[string]any) error
	RecordExecutionFinished(ctx context.Context, alertID string, actor Actor, taskID string, payload map[string]any) error
}

// recordExecutionTimeline 回写告警时间线（best-effort）：失败仅记 warn，不影响主流程。
func (s *TaskService) recordExecutionTimeline(ctx context.Context, eventType, alertID, taskID string, record func() error) {
	if s == nil || s.timeline == nil {
		return
	}
	if err := record(); err != nil {
		logger.From(ctx).Warn("execution timeline write failed",
			logger.String("event_type", eventType),
			logger.String("task_id", taskID),
			logger.String("alert_id", alertID),
			logger.Error(err),
		)
	}
}
