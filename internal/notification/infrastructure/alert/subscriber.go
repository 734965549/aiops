// Package alert 实现告警上下文 firing/recovery 钩子接口的通知订阅器
// （波次 2：全局配置绑定 + 按告警合并摘要噪音控制）。
// 方向：notification 实现 alert 定义的端口，不允许反向依赖。
package alert

import (
	"context"
	"fmt"
	"time"

	alertdomain "github.com/734965549/aiops/internal/alert/domain"
	notifapp "github.com/734965549/aiops/internal/notification/application"
	"github.com/734965549/aiops/internal/notification/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// 事件目录 source_type（契约 ops/notification-contract.md §4）。
const (
	SourceTypeAlertFiring    = "alert_firing"
	SourceTypeAlertRecovered = "alert_recovered"
)

// SendPort 通知发送端口（由 notifapp.Service 满足，测试可 fake）。
type SendPort interface {
	Send(ctx context.Context, cmd notifapp.SendCommand) (*domain.Message, error)
}

// MessageLookup 发送记录查询端口：恢复通知生命周期内去重。
type MessageLookup interface {
	List(ctx context.Context, filter domain.MessageFilter) ([]*domain.Message, int64, error)
}

// EventSubscriber 告警事件通知订阅器。
//
// 噪音控制语义（用户决策：按告警合并摘要）：
//   - firing 仅在 OccurrenceCount==1（新建告警记录）时发送；重复触发与恢复后
//     重开都不通知——告警记录本身就是生命周期容器（closed 重开会产生新记录新 seq）。
//   - recovered 经发送记录去重：同一 alert_id 已有 alert_recovered 记录则跳过，
//     flap 场景（恢复->再触发->再恢复）不重复通知。去重查询失败时 fail-closed
//     跳过并写 warn——噪音控制优先于单条可达性。
//
// 发送失败不抛错：消息记录本身带 failed 终态，自动重试 worker 可接管。
type EventSubscriber struct {
	sender     SendPort
	messages   MessageLookup
	channelID  string
	templateID string
	now        func() time.Time
}

// NewEventSubscriber 构造订阅器；channelID 为空时全部事件静默跳过（配置未绑定）。
func NewEventSubscriber(sender SendPort, messages MessageLookup, channelID, templateID string) *EventSubscriber {
	return &EventSubscriber{
		sender: sender, messages: messages,
		channelID: channelID, templateID: templateID,
		now: time.Now,
	}
}

// Enabled 是否绑定通道。
func (s *EventSubscriber) Enabled() bool {
	return s != nil && s.channelID != ""
}

func alertVars(alert *alertdomain.Alert) map[string]string {
	return map[string]string{
		"alert_id": alert.ID, "alert_name": alert.Name, "severity": string(alert.Severity),
		"status": string(alert.Status), "environment": alert.Environment,
		"resource_name": alert.ResourceName, "application_name": alert.ApplicationName,
		"occurrence_count": fmt.Sprintf("%d", alert.OccurrenceCount),
	}
}

// OnAlertFiring 实现 alertapp.AlertFiringHook。
func (s *EventSubscriber) OnAlertFiring(ctx context.Context, alert *alertdomain.Alert) {
	if !s.Enabled() || alert == nil {
		return
	}
	if alert.OccurrenceCount > 1 {
		return
	}
	vars := alertVars(alert)
	content := fmt.Sprintf("级别 %s｜环境 %s｜资源 %s｜应用 %s",
		alert.Severity, emptyDash(alert.Environment), emptyDash(alert.ResourceName), emptyDash(alert.ApplicationName))
	s.send(ctx, vars,
		fmt.Sprintf("告警触发：%s", alert.Name),
		content,
		SourceTypeAlertFiring, alert.ID)
}

// OnAlertRecovered 实现 alertapp.AlertRecoveryHook。
func (s *EventSubscriber) OnAlertRecovered(ctx context.Context, alert *alertdomain.Alert) {
	if !s.Enabled() || alert == nil {
		return
	}
	items, _, err := s.messages.List(ctx, domain.MessageFilter{
		SourceType: SourceTypeAlertRecovered, SourceID: alert.ID, Page: 1, PageSize: 1,
	})
	if err != nil {
		logger.From(ctx).Warn("alert recovery notify dedup query failed, skipping",
			logger.String("alert_id", alert.ID), logger.Error(err))
		return
	}
	if len(items) > 0 {
		return
	}
	vars := alertVars(alert)
	content := fmt.Sprintf("级别 %s｜环境 %s｜资源 %s｜累计触发 %d 次",
		alert.Severity, emptyDash(alert.Environment), emptyDash(alert.ResourceName), alert.OccurrenceCount)
	s.send(ctx, vars,
		fmt.Sprintf("告警恢复：%s", alert.Name),
		content,
		SourceTypeAlertRecovered, alert.ID)
}

func (s *EventSubscriber) send(ctx context.Context, vars map[string]string, title, content, sourceType, sourceID string) {
	_, err := s.sender.Send(ctx, notifapp.SendCommand{
		ChannelID: s.channelID, TemplateID: s.templateID, Vars: vars,
		Title: title, Content: content, SourceType: sourceType, SourceID: sourceID,
	})
	if err != nil {
		// 失败语义已在消息记录（failed + last_error）；这里只补一条日志，不阻断钩子链。
		logger.From(ctx).Warn("alert event notification send failed",
			logger.String("source_type", sourceType), logger.String("source_id", sourceID),
			logger.Error(err))
	}
}

func emptyDash(v string) string {
	if v == "" {
		return "-"
	}
	return v
}
