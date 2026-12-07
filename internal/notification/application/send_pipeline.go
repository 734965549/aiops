package application

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/734965549/aiops/internal/notification/domain"
	"github.com/734965549/aiops/pkg/pagination"
)

// SendCommand 发送命令——其他上下文（巡检/告警等）经此端口调用，不感知通道细节。
type SendCommand struct {
	ChannelID  string
	TemplateID string            // 可空：空表示直接发送 Title/Content 原文
	Vars       map[string]string // 模板渲染变量
	Title      string
	Content    string
	Receiver   string
	SourceType string
	SourceID   string
}

// Validate 基本不变量。
func (c SendCommand) Validate() error {
	if strings.TrimSpace(c.ChannelID) == "" {
		return errors.New("channel_id is required")
	}
	if strings.TrimSpace(c.SourceType) == "" {
		return errors.New("source_type is required")
	}
	return nil
}

// Send 同步发送管线：校验 → 渲染 → 落记录(pending) → 状态机推进 → 调用 sender → 终态落库。
// v1 语义（经确认登记）：同步直发，失败即 failed 记录，无自动重试；调用方拿到 message 与发送错误。
func (s *Service) Send(ctx context.Context, cmd SendCommand) (*domain.Message, error) {
	if err := cmd.Validate(); err != nil {
		return nil, err
	}
	channel, err := s.requireChannel(ctx, cmd.ChannelID)
	if err != nil {
		return nil, err
	}
	if !channel.Enabled {
		return nil, errors.New("channel is disabled")
	}
	sender, err := s.senders.Resolve(channel.ChannelType)
	if err != nil {
		return nil, err
	}

	title, content := cmd.Title, cmd.Content
	templateID := ""
	if tid := strings.TrimSpace(cmd.TemplateID); tid != "" {
		tpl, terr := s.requireTemplate(ctx, tid)
		if terr != nil {
			return nil, terr
		}
		if !tpl.Enabled {
			return nil, errors.New("template is disabled")
		}
		if tpl.ChannelType != channel.ChannelType {
			return nil, fmt.Errorf("template channel_type %s does not match channel %s", tpl.ChannelType, channel.ChannelType)
		}
		title = domain.RenderTemplate(tpl.TitleTemplate, cmd.Vars)
		content = domain.RenderTemplate(tpl.BodyTemplate, cmd.Vars)
		templateID = tpl.TemplateID
	}
	if strings.TrimSpace(content) == "" {
		return nil, errors.New("rendered content is empty")
	}

	now := s.now()
	message := domain.NewMessage(
		uuid.NewString(), channel.ChannelID, templateID,
		strings.TrimSpace(cmd.Receiver), title, content,
		cmd.SourceType, cmd.SourceID, now,
	)
	message.MaxAttempts = s.maxAttempts
	if err := s.messages.Create(ctx, message); err != nil {
		return nil, fmt.Errorf("persist message failed: %w", err)
	}
	s.deliver(ctx, message, channel, sender)
	return message, s.sendErrorOf(message)
}

func (s *Service) deliver(ctx context.Context, message *domain.Message, channel *domain.Channel, sender Sender) {
	now := s.now()
	if err := message.MarkSending(now); err != nil {
		return
	}
	_ = s.messages.Update(ctx, message)
	sendErr := sender.Send(ctx, channel, message.Title, message.Content)
	finish := s.now()
	if sendErr != nil {
		_ = message.MarkFailed(sendErr, finish)
	} else {
		_ = message.MarkSuccess(finish)
	}
	// 终态落库失败只影响状态可见性，记录本身已存在；错误经返回值链上浮在日志层处理。
	_ = s.messages.Update(ctx, message)
}

func (s *Service) sendErrorOf(message *domain.Message) error {
	if message.Status == domain.MessageStatusFailed && message.LastError != "" {
		return errors.New("delivery failed: " + message.LastError)
	}
	return nil
}

// TestSend 通道测试发送：固定 source_type=test，内容带测试标注，不产生业务误报。
func (s *Service) TestSend(ctx context.Context, channelID string) (*domain.Message, error) {
	return s.Send(ctx, SendCommand{
		ChannelID:  channelID,
		Title:      "AIOps 通知通道测试",
		Content:    "这是一条通道连通性测试消息，无需处理。",
		SourceType: "test",
		SourceID:   channelID,
	})
}

// Resend 手动重发失败记录（v1 语义：原记录状态机重走，attempts 累计）。
func (s *Service) Resend(ctx context.Context, messageID string) (*domain.Message, error) {
	message, err := s.messages.GetByID(ctx, messageID)
	if err != nil {
		return nil, fmt.Errorf("query message failed: %w", err)
	}
	if message == nil {
		return nil, errors.New("message not found")
	}
	channel, sender, err := s.resolveChannelSender(ctx, message.ChannelID)
	if err != nil {
		return nil, err
	}
	if err := message.ResetForResend(s.now()); err != nil {
		return nil, err
	}
	if err := s.messages.Update(ctx, message); err != nil {
		return nil, fmt.Errorf("update message failed: %w", err)
	}
	s.deliver(ctx, message, channel, sender)
	s.audit.Record(ctx, "notification_message_resent", "notification_message", message.MessageID, message.Title)
	return message, s.sendErrorOf(message)
}

// resolveChannelSender 重投前置校验（手动重发与自动重试 worker 共用）：
// 通道必须存在、启用且类型有 sender 实现。校验先于状态重置——校验失败
// 不消耗 attempts（消息保持 failed 原态，不因无效重试而膨胀计数）。
func (s *Service) resolveChannelSender(ctx context.Context, channelID string) (*domain.Channel, Sender, error) {
	channel, err := s.requireChannel(ctx, channelID)
	if err != nil {
		return nil, nil, err
	}
	if !channel.Enabled {
		return nil, nil, errors.New("channel is disabled")
	}
	sender, err := s.senders.Resolve(channel.ChannelType)
	if err != nil {
		return nil, nil, err
	}
	return channel, sender, nil
}

// ListMessages 发送记录分页查询。
func (s *Service) ListMessages(ctx context.Context, filter domain.MessageFilter) pagination.Result[*domain.Message] {
	items, total, err := s.messages.List(ctx, filter)
	if err != nil {
		return pagination.NewResult([]*domain.Message{}, 0, pagination.Query{Page: filter.Page, PageSize: filter.PageSize})
	}
	return pagination.NewResult(items, total, pagination.Query{Page: filter.Page, PageSize: filter.PageSize})
}

// GetMessage 发送记录详情。
func (s *Service) GetMessage(ctx context.Context, messageID string) (*domain.Message, error) {
	message, err := s.messages.GetByID(ctx, messageID)
	if err != nil {
		return nil, fmt.Errorf("query message failed: %w", err)
	}
	if message == nil {
		return nil, errors.New("message not found")
	}
	return message, nil
}
