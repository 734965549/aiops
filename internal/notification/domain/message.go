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

// RetryBackoffCap 指数退避上限：防止高尝试次数下等待无限膨胀。
const RetryBackoffCap = 30 * time.Minute

// RetryBackoff 第 attempt 次发送（1 起计）失败后的重试等待时长：base*2^(attempt-1)，封顶 30 分钟。
func RetryBackoff(attempt int, base time.Duration) time.Duration {
	if base <= 0 {
		base = time.Minute
	}
	if attempt < 1 {
		attempt = 1
	}
	shift := attempt - 1
	if shift > 20 {
		shift = 20
	}
	d := base << shift
	if d <= 0 || d > RetryBackoffCap {
		return RetryBackoffCap
	}
	return d
}

// Retryable 自动重试资格：failed 终态、attempts 未达上限、退避窗口已过。
// updated_at 是最近一次失败时间；手动重发中的消息状态已离开 failed，天然排除。
func (m *Message) Retryable(now time.Time, base time.Duration) bool {
	if m.Status != MessageStatusFailed {
		return false
	}
	if m.MaxAttempts > 0 && m.Attempts >= m.MaxAttempts {
		return false
	}
	return !now.Before(m.UpdatedAt.Add(RetryBackoff(m.Attempts, base)))
}

// MessageFilter 发送记录过滤。
type MessageFilter struct {
	ChannelID  string
	Status     string
	SourceType string
	SourceID   string
	Page       int
	PageSize   int
}

// MessageRepository 发送记录持久化端口。
type MessageRepository interface {
	Create(ctx context.Context, message *Message) error
	Update(ctx context.Context, message *Message) error
	GetByID(ctx context.Context, messageID string) (*Message, error)
	List(ctx context.Context, filter MessageFilter) ([]*Message, int64, error)
	// ListFailedForRetry 取 failed 且 attempts 未达上限的记录（按 updated_at 升序，最老优先），
	// 退避窗口判定由调用方在内存中完成——量级为运维通知，不值得引入 SQL 时间表达式。
	ListFailedForRetry(ctx context.Context, limit int) ([]*Message, error)
	// MarkPendingIfFailed 条件重置（WHERE status='failed'）：自动重试与手动重发并发时
	// 只有一个获胜，避免同一记录被两路并发投递。返回是否重置成功。
	MarkPendingIfFailed(ctx context.Context, messageID string, now time.Time) (bool, error)
}
