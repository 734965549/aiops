package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ticket/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// NotificationSendCommand 工单上下文的通知命令——Ticket 定义端口、Notification 实现，
// 依赖方向保持 notification 不感知工单业务（与 inspection 同一先例，
// ops/notification-contract.md §4）。
type NotificationSendCommand struct {
	ChannelID  string
	TemplateID string
	Vars       map[string]string
	Title      string
	Content    string
	SourceType string
	SourceID   string
}

// NotificationSender 通知发送端口（装配层注入；nil 表示未装配，通知跳过）。
type NotificationSender interface {
	SendNotification(ctx context.Context, cmd NotificationSendCommand) error
}

// 工单事件类型（契约事件目录登记，批次 X2）。
const (
	SourceTypeTicketCreated      = "ticket_created"
	SourceTypeTicketTransitioned = "ticket_transitioned"
	SourceTypeTicketAssigned     = "ticket_assigned"
)

// SetNotifier 注入通知端口与通道绑定（可选）。channelID 为空视为未绑定，
// 全部事件静默跳过——绑定经平台级配置 `notification.ticket_events_channel_id`
// 注入（与告警/执行事件同一全局配置绑定先例）。
func (s *Service) SetNotifier(sender NotificationSender, channelID, templateID string) {
	s.notifier = sender
	s.notifyChannelID = strings.TrimSpace(channelID)
	s.notifyTemplateID = strings.TrimSpace(templateID)
}

// notifyEnabled 通知是否可用：端口与通道绑定缺一不可。
func (s *Service) notifyEnabled() bool {
	return s.notifier != nil && s.notifyChannelID != ""
}

func actorNameOf(actor Actor) string {
	if name := strings.TrimSpace(actor.DisplayName); name != "" {
		return name
	}
	return strings.TrimSpace(actor.UserID)
}

func ticketVars(ticket *domain.Ticket, actor Actor) map[string]string {
	return map[string]string{
		"ticket_id": ticket.TicketID, "title": ticket.Title,
		"category": string(ticket.Category), "priority": string(ticket.Priority),
		"status": string(ticket.Status), "actor": actorNameOf(actor),
		"creator_name": ticket.CreatorName, "assignee_name": ticket.AssigneeName,
	}
}

// notifyTicketEvent 工单事件通知统一出口：best-effort——未启用或发送失败
// 均不影响工单主链路，失败语义体现在通知发送记录本身（与巡检同口径）。
// 工单是低频人工驱动事件，不做 firing/recovered 式去重噪音控制。
func (s *Service) notifyTicketEvent(ctx context.Context, ticket *domain.Ticket, actor Actor, sourceType, title, content string) {
	if !s.notifyEnabled() || ticket == nil {
		return
	}
	if err := s.notifier.SendNotification(ctx, NotificationSendCommand{
		ChannelID:  s.notifyChannelID,
		TemplateID: s.notifyTemplateID,
		Vars:       ticketVars(ticket, actor),
		Title:      title,
		Content:    content,
		SourceType: sourceType,
		SourceID:   ticket.TicketID,
	}); err != nil {
		logger.From(ctx).Warn("ticket event notification send failed",
			logger.String("source_type", sourceType), logger.String("ticket_id", ticket.TicketID),
			logger.Error(err))
	}
}

// notifyCreated 工单创建事件。
func (s *Service) notifyCreated(ctx context.Context, ticket *domain.Ticket, actor Actor) {
	content := fmt.Sprintf("%s 创建工单 [%s/%s] %s",
		actorNameOf(actor), ticket.Category, ticket.Priority, ticket.Title)
	s.notifyTicketEvent(ctx, ticket, actor, SourceTypeTicketCreated,
		fmt.Sprintf("工单创建：%s", ticket.Title), content)
}

// notifyTransitioned 工单状态流转事件。
func (s *Service) notifyTransitioned(ctx context.Context, ticket *domain.Ticket, actor Actor, from domain.Status) {
	content := fmt.Sprintf("%s 将工单 [%s] %s 从 %s 流转为 %s",
		actorNameOf(actor), ticket.Priority, ticket.Title, from, ticket.Status)
	s.notifyTicketEvent(ctx, ticket, actor, SourceTypeTicketTransitioned,
		fmt.Sprintf("工单流转：%s → %s", ticket.Title, ticket.Status), content)
}

// notifyAssigned 工单指派事件。
func (s *Service) notifyAssigned(ctx context.Context, ticket *domain.Ticket, actor Actor) {
	assignee := strings.TrimSpace(ticket.AssigneeName)
	if assignee == "" {
		assignee = strings.TrimSpace(ticket.AssigneeID)
	}
	content := fmt.Sprintf("%s 将工单 [%s] %s 指派给 %s",
		actorNameOf(actor), ticket.Priority, ticket.Title, assignee)
	s.notifyTicketEvent(ctx, ticket, actor, SourceTypeTicketAssigned,
		fmt.Sprintf("工单指派：%s → %s", ticket.Title, assignee), content)
}
