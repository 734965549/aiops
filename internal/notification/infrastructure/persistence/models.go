// Package persistence Notification 上下文的 GORM 持久化实现。
package persistence

import (
	"time"

	"github.com/734965549/aiops/internal/notification/domain"
	"github.com/734965549/aiops/pkg/database"
)

// ChannelModel 通道表模型。
type ChannelModel struct {
	database.BaseModel
	ChannelID      string    `gorm:"column:channel_id;size:64;uniqueIndex"`
	Name           string    `gorm:"column:name;size:128"`
	ChannelType    string    `gorm:"column:channel_type;size:32"`
	Endpoint       string    `gorm:"column:endpoint;type:text"`
	SecretRef      string    `gorm:"column:secret_ref;size:255"`
	Enabled        bool      `gorm:"column:enabled"`
	TimeoutSeconds int       `gorm:"column:timeout_seconds"`
	Description    string    `gorm:"column:description;size:512"`
	CreatedAt      time.Time `gorm:"column:created_at"`
	UpdatedAt      time.Time `gorm:"column:updated_at"`
}

func (ChannelModel) TableName() string { return "notification_channel" }

func channelToDomain(m *ChannelModel) *domain.Channel {
	return &domain.Channel{
		ChannelID:      m.ChannelID,
		Name:           m.Name,
		ChannelType:    domain.ChannelType(m.ChannelType),
		Endpoint:       m.Endpoint,
		SecretRef:      m.SecretRef,
		Enabled:        m.Enabled,
		TimeoutSeconds: m.TimeoutSeconds,
		Description:    m.Description,
		CreatedAt:      m.CreatedAt,
		UpdatedAt:      m.UpdatedAt,
	}
}

func channelFromDomain(d *domain.Channel) *ChannelModel {
	return &ChannelModel{
		ChannelID:      d.ChannelID,
		Name:           d.Name,
		ChannelType:    string(d.ChannelType),
		Endpoint:       d.Endpoint,
		SecretRef:      d.SecretRef,
		Enabled:        d.Enabled,
		TimeoutSeconds: d.TimeoutSeconds,
		Description:    d.Description,
		CreatedAt:      d.CreatedAt,
		UpdatedAt:      d.UpdatedAt,
	}
}

// TemplateModel 模板表模型。
type TemplateModel struct {
	database.BaseModel
	TemplateID    string    `gorm:"column:template_id;size:64;uniqueIndex"`
	Name          string    `gorm:"column:name;size:128"`
	ChannelType   string    `gorm:"column:channel_type;size:32"`
	TitleTemplate string    `gorm:"column:title_template;type:text"`
	BodyTemplate  string    `gorm:"column:body_template;type:text"`
	Enabled       bool      `gorm:"column:enabled"`
	Description   string    `gorm:"column:description;size:512"`
	CreatedAt     time.Time `gorm:"column:created_at"`
	UpdatedAt     time.Time `gorm:"column:updated_at"`
}

func (TemplateModel) TableName() string { return "notification_template" }

func templateToDomain(m *TemplateModel) *domain.Template {
	return &domain.Template{
		TemplateID:    m.TemplateID,
		Name:          m.Name,
		ChannelType:   domain.ChannelType(m.ChannelType),
		TitleTemplate: m.TitleTemplate,
		BodyTemplate:  m.BodyTemplate,
		Enabled:       m.Enabled,
		Description:   m.Description,
		CreatedAt:     m.CreatedAt,
		UpdatedAt:     m.UpdatedAt,
	}
}

func templateFromDomain(d *domain.Template) *TemplateModel {
	return &TemplateModel{
		TemplateID:    d.TemplateID,
		Name:          d.Name,
		ChannelType:   string(d.ChannelType),
		TitleTemplate: d.TitleTemplate,
		BodyTemplate:  d.BodyTemplate,
		Enabled:       d.Enabled,
		Description:   d.Description,
		CreatedAt:     d.CreatedAt,
		UpdatedAt:     d.UpdatedAt,
	}
}

// MessageModel 发送记录表模型。
type MessageModel struct {
	database.BaseModel
	MessageID   string     `gorm:"column:message_id;size:64;uniqueIndex"`
	ChannelID   string     `gorm:"column:channel_id;size:64;index"`
	TemplateID  string     `gorm:"column:template_id;size:64"`
	Receiver    string     `gorm:"column:receiver;size:255"`
	Title       string     `gorm:"column:title;size:512"`
	Content     string     `gorm:"column:content;type:text"`
	Status      string     `gorm:"column:status;size:32;index"`
	Attempts    int        `gorm:"column:attempts"`
	MaxAttempts int        `gorm:"column:max_attempts"`
	LastError   string     `gorm:"column:last_error;size:1024"`
	SourceType  string     `gorm:"column:source_type;size:64"`
	SourceID    string     `gorm:"column:source_id;size:64"`
	SentAt      *time.Time `gorm:"column:sent_at"`
	CreatedAt   time.Time  `gorm:"column:created_at"`
	UpdatedAt   time.Time  `gorm:"column:updated_at"`
}

func (MessageModel) TableName() string { return "notification_message" }

func messageToDomain(m *MessageModel) *domain.Message {
	return &domain.Message{
		MessageID:   m.MessageID,
		ChannelID:   m.ChannelID,
		TemplateID:  m.TemplateID,
		Receiver:    m.Receiver,
		Title:       m.Title,
		Content:     m.Content,
		Status:      domain.MessageStatus(m.Status),
		Attempts:    m.Attempts,
		MaxAttempts: m.MaxAttempts,
		LastError:   m.LastError,
		SourceType:  m.SourceType,
		SourceID:    m.SourceID,
		SentAt:      m.SentAt,
		CreatedAt:   m.CreatedAt,
		UpdatedAt:   m.UpdatedAt,
	}
}

func messageFromDomain(d *domain.Message) *MessageModel {
	return &MessageModel{
		MessageID:   d.MessageID,
		ChannelID:   d.ChannelID,
		TemplateID:  d.TemplateID,
		Receiver:    d.Receiver,
		Title:       d.Title,
		Content:     d.Content,
		Status:      string(d.Status),
		Attempts:    d.Attempts,
		MaxAttempts: d.MaxAttempts,
		LastError:   d.LastError,
		SourceType:  d.SourceType,
		SourceID:    d.SourceID,
		SentAt:      d.SentAt,
		CreatedAt:   d.CreatedAt,
		UpdatedAt:   d.UpdatedAt,
	}
}
