package domain

import (
	"context"
	"errors"
	"time"
)

// MessageStatus 发送记录状态机：pending -> sending -> success|failed。
// v1 无自动重试 worker；手动重发在失败记录上重新走 pending 路径（attempts 递增）。
type MessageStatus string

const (
	MessageStatusPending MessageStatus = "pending"
	MessageStatusSending MessageStatus = "sending"
	MessageStatusSuccess MessageStatus = "success"
	MessageStatusFailed  MessageStatus = "failed"
)

// Message 发送记录。content 为渲染后文本（服务端渲染时已脱敏）；
// 永远不含通道凭据。source_type 事件目录登记于 ops/notification-contract.md。
type Message struct {
	MessageID   string
	ChannelID   string
	TemplateID  string
	Receiver    string
	Title       string
	Content     string
	Status      MessageStatus
	Attempts    int
	MaxAttempts int
	LastError   string
	SourceType  string
	SourceID    string
	SentAt      *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// NewMessage 创建待发送记录。
func NewMessage(messageID, channelID, templateID, receiver, title, content, sourceType, sourceID string, now time.Time) *Message {
	return &Message{
		MessageID:   messageID,
		ChannelID:   channelID,
		TemplateID:  templateID,
		Receiver:    receiver,
		Title:       title,
		Content:     content,
		Status:      MessageStatusPending,
		MaxAttempts: 1,
		SourceType:  sourceType,
		SourceID:    sourceID,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

// MarkSending 进入发送中。
func (m *Message) MarkSending(now time.Time) error {
	if m.Status != MessageStatusPending {
		return errors.New("only pending message can start sending")
	}
	m.Status = MessageStatusSending
	m.Attempts++
	m.UpdatedAt = now
	return nil
}

// MarkSuccess 发送成功。
func (m *Message) MarkSuccess(now time.Time) error {
	if m.Status != MessageStatusSending {
		return errors.New("only sending message can succeed")
	}
	m.Status = MessageStatusSuccess
	m.SentAt = &now
	m.UpdatedAt = now
	return nil
}

// MarkFailed 发送失败（错误摘要截断存储，不含凭据）。
func (m *Message) MarkFailed(err error, now time.Time) error {
	if m.Status != MessageStatusSending {
		return errors.New("only sending message can fail")
	}
	m.Status = MessageStatusFailed
	summary := ""
	if err != nil {
		summary = err.Error()
		if len(summary) > 500 {
			summary = summary[:500]
		}
	}
	m.LastError = summary
	m.UpdatedAt = now
	return nil
}

// CanResend v1 手动重发语义：失败记录可重发。
func (m *Message) CanResend() bool {
	return m.Status == MessageStatusFailed
}

// ResetForResend 手动重发重置状态机（attempts 保留累计）。
func (m *Message) ResetForResend(now time.Time) error {
	if !m.CanResend() {
		return errors.New("only failed message can be resent")
	}
	m.Status = MessageStatusPending
	m.UpdatedAt = now
	return nil
}

// MessageFilter 发送记录过滤。
type MessageFilter struct {
	ChannelID  string
	Status     string
	SourceType string
	Page       int
	PageSize   int
}

// MessageRepository 发送记录持久化端口。
type MessageRepository interface {
	Create(ctx context.Context, message *Message) error
	Update(ctx context.Context, message *Message) error
	GetByID(ctx context.Context, messageID string) (*Message, error)
	List(ctx context.Context, filter MessageFilter) ([]*Message, int64, error)
}
