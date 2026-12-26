// Package domain 定义 AI 运维助手会话上下文与仓储契约。
//
// 会话只保存用户可见的对话内容、页面上下文、工具调用结果摘要与证据引用；
// 不保存模型密钥、Prompt 明文或任何凭据。
package domain

import (
	"context"
	"errors"
	"strings"
	"time"
)

// ErrSessionNotFound 表示会话不存在或不属于当前用户。
var ErrSessionNotFound = errors.New("ai chat session not found")

// ErrMessageNotFound 表示消息不存在或不属于该会话。
var ErrMessageNotFound = errors.New("ai chat message not found")

// ErrDuplicateClientMessage 表示同一会话内 client_message_id 已被使用，
// 由仓储的部分唯一索引（migration 0050）保证，用于超时重试的幂等处理。
var ErrDuplicateClientMessage = errors.New("ai chat message client id already used")

// MaxTitleRunes 是会话标题最大字符数（按 rune 截断，避免截断 UTF-8）。
const MaxTitleRunes = 60

// SessionStatus 表示会话状态。
type SessionStatus string

const (
	SessionStatusActive   SessionStatus = "active"
	SessionStatusArchived SessionStatus = "archived"
)

func (s SessionStatus) IsValid() bool {
	switch s {
	case SessionStatusActive, SessionStatusArchived:
		return true
	default:
		return false
	}
}

// MessageRole 表示消息角色。
type MessageRole string

const (
	RoleUser      MessageRole = "user"
	RoleAssistant MessageRole = "assistant"
)

func (r MessageRole) IsValid() bool {
	switch r {
	case RoleUser, RoleAssistant:
		return true
	default:
		return false
	}
}

// Feedback 表示用户对 AI 回答的反馈。
type Feedback string

const (
	FeedbackNone    Feedback = ""
	FeedbackValid   Feedback = "valid"
	FeedbackInvalid Feedback = "invalid"
)

func (f Feedback) IsValid() bool {
	switch f {
	case FeedbackNone, FeedbackValid, FeedbackInvalid:
		return true
	default:
		return false
	}
}

// SessionContext 是会话关联的页面上下文；只存业务标识，不存凭据。
type SessionContext struct {
	Page          string `json:"page"`
	PageTitle     string `json:"page_title"`
	AlertID       string `json:"alert_id"`
	ApplicationID string `json:"application_id"`
	ResourceID    string `json:"resource_id"`
	ResourceType  string `json:"resource_type"`
	ExecutionID   string `json:"execution_id"`
	TimeRange     string `json:"time_range"`
	// From / To 是页面选择的分析时段（Unix 秒）；两者同时存在且 from < to 时生效。
	From int64 `json:"from,omitempty"`
	To   int64 `json:"to,omitempty"`
	// Namespace / Metric 是观测页选中的指标查询条件；只允许业务字段，不存标签原文。
	Namespace string `json:"namespace,omitempty"`
	Metric    string `json:"metric,omitempty"`
	// ProviderID 是会话选定的对话模型（ai_provider.provider_id）；空表示使用默认模型。
	ProviderID string `json:"provider_id,omitempty"`
}

// IsEmpty 表示没有可用于 AI 推理的上下文。
func (c SessionContext) IsEmpty() bool {
	return strings.TrimSpace(c.AlertID) == "" &&
		strings.TrimSpace(c.ApplicationID) == "" &&
		strings.TrimSpace(c.ResourceID) == "" &&
		strings.TrimSpace(c.ExecutionID) == ""
}

// Normalize 去除首尾空白并约束长度。
func (c SessionContext) Normalize() SessionContext {
	return SessionContext{
		Page:          truncate(strings.TrimSpace(c.Page), 64),
		PageTitle:     truncate(strings.TrimSpace(c.PageTitle), 128),
		AlertID:       truncate(strings.TrimSpace(c.AlertID), 64),
		ApplicationID: truncate(strings.TrimSpace(c.ApplicationID), 64),
		ResourceID:    truncate(strings.TrimSpace(c.ResourceID), 128),
		ResourceType:  truncate(strings.TrimSpace(c.ResourceType), 64),
		ExecutionID:   truncate(strings.TrimSpace(c.ExecutionID), 64),
		TimeRange:     truncate(strings.TrimSpace(c.TimeRange), 32),
		From:          c.From,
		To:            c.To,
		Namespace:     truncate(strings.TrimSpace(c.Namespace), 128),
		Metric:        truncate(strings.TrimSpace(c.Metric), 128),
		ProviderID:    truncate(strings.TrimSpace(c.ProviderID), 64),
	}
}

// Session 是一次 AI 助手会话。
type Session struct {
	SessionID string
	UserID    string
	Title     string
	Context   SessionContext
	Status    SessionStatus
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ToolCall 记录一次工具权限校验与调用结果（不含 Prompt 与凭据）。
type ToolCall struct {
	ToolCode string `json:"tool_code"`
	Allowed  bool   `json:"allowed"`
	Mode     string `json:"mode,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Status   string `json:"status"`
	Summary  string `json:"summary,omitempty"`
	// Round 是 agent 循环内的执行轮次（1 起）；0 表示非循环路径
	// （预取/执行提议权限校验/历史消息）。2026-12-07 起写入，历史数据无此字段。
	Round int `json:"round,omitempty"`
}

// Reference 是回答引用的数据来源，可跳转到对应页面。
type Reference struct {
	Type  string `json:"type"`
	ID    string `json:"id"`
	Label string `json:"label"`
	URL   string `json:"url,omitempty"`
}

// Message 是会话中的一条消息。
// assistant 消息的 Content 保存结构化回答 JSON，读取时由 application 解析。
type Message struct {
	MessageID string
	SessionID string
	Role      MessageRole
	Content   string
	// Images 是用户消息附图的 data URL 数组（migration 0059），仅 user 消息写入；
	// 元素为 data:image/(png|jpeg|webp);base64,... 形式，校验规则见 application 层。
	Images     []string
	ToolCalls  []ToolCall
	References []Reference
	Feedback   Feedback
	// ClientMessageID 是客户端幂等键，仅 user 消息写入；空表示未提供。
	ClientMessageID string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// CanSendMessage 表示会话是否允许继续发送消息（归档会话只读）。
func (s Session) CanSendMessage() bool {
	return s.Status != SessionStatusArchived
}

// SessionTouch 描述与消息落库同一事务内的会话更新。
type SessionTouch struct {
	// Title 非空时更新会话标题（首条用户消息写入）。
	Title string
	// Context 非 nil 时更新会话页面上下文（浮层从不同页面带入新上下文）。
	Context *SessionContext
	// UpdatedAt 用于推进会话排序时间。
	UpdatedAt time.Time
}

// SessionRepository 是 AI 会话的持久化端口。
type SessionRepository interface {
	Create(ctx context.Context, session Session) error
	Get(ctx context.Context, sessionID string) (*Session, error)
	ListByUser(ctx context.Context, userID string, limit int) ([]Session, error)
	// AppendMessage 在同一事务内写入消息并更新会话（标题/上下文/updated_at）。
	AppendMessage(ctx context.Context, message Message, touch SessionTouch) error
	ListMessages(ctx context.Context, sessionID string, limit int) ([]Message, error)
	// ListRecentMessages 返回最近 limit 条消息，按时间升序返回，用于对话与模型历史。
	ListRecentMessages(ctx context.Context, sessionID string, limit int) ([]Message, error)
	// ListMessagesBefore 返回早于 beforeMessageID 的最近 limit 条消息（按时间升序）；
	// beforeMessageID 为空时等价 ListRecentMessages（尾页）；游标消息不属于该会话或不存在时按尾页处理。
	ListMessagesBefore(ctx context.Context, sessionID, beforeMessageID string, limit int) ([]Message, error)
	GetMessage(ctx context.Context, sessionID, messageID string) (*Message, error)
	SetFeedback(ctx context.Context, sessionID, messageID string, feedback Feedback, updatedAt time.Time) error
	// SetStatus 流转会话状态（active <-> archived）；会话不存在时返回 ErrSessionNotFound。
	SetStatus(ctx context.Context, sessionID string, status SessionStatus, updatedAt time.Time) error
	// Delete 在同一事务内删除会话及其全部消息；会话不存在时返回 ErrSessionNotFound。
	Delete(ctx context.Context, sessionID string) error
	// FindUserMessageByClientID 按会话与客户端幂等键查找已存在的用户消息；不存在返回 (nil, nil)。
	FindUserMessageByClientID(ctx context.Context, sessionID, clientMessageID string) (*Message, error)
	// FindAssistantAnswer 返回指定用户消息之后的第一条 assistant 消息；不存在返回 (nil, nil)。
	FindAssistantAnswer(ctx context.Context, sessionID, userMessageID string) (*Message, error)
}

// NewSessionTitle 从首条用户消息生成会话标题。
func NewSessionTitle(content string) string {
	title := strings.Join(strings.Fields(strings.TrimSpace(content)), " ")
	if title == "" {
		return "新会话"
	}
	return truncate(title, MaxTitleRunes)
}

func truncate(value string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}
