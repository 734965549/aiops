package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/734965549/aiops/internal/notification/domain"
	"github.com/734965549/aiops/pkg/pagination"
)

type actorContextKey struct{}

// WithActor 将操作者写入 ctx（handler 层注入，gin 键不自动传播到 request ctx）。
func WithActor(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, actorContextKey{}, userID)
}

// ActorFromContext 提取操作者；缺失返回空串（审计适配器如实记录为空而非臆造）。
func ActorFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(actorContextKey{}).(string); ok {
		return v
	}
	return ""
}

// AuditRecorder 审计端口（装配层注入；动作名见 ops/notification-contract.md）。
type AuditRecorder interface {
	Record(ctx context.Context, action, resourceType, resourceID, detail string)
}

type noopAudit struct{}

func (noopAudit) Record(context.Context, string, string, string, string) {}

// Service Notification 应用服务。
type Service struct {
	channels  domain.ChannelRepository
	templates domain.TemplateRepository
	messages  domain.MessageRepository
	senders   *SenderRegistry
	audit     AuditRecorder
	now       func() time.Time

	// 重试语义配置（ConfigureRetry 注入；零值 = v1 手动重发语义：
	// maxAttempts=1 时新消息一次失败即不再自动重试）。
	maxAttempts int
	baseBackoff time.Duration
}

// NewService 装配服务；audit 可空（降级 noop，装配层必须注入真实实现）。
func NewService(channels domain.ChannelRepository, templates domain.TemplateRepository, messages domain.MessageRepository, senders *SenderRegistry, audit AuditRecorder) *Service {
	if audit == nil {
		audit = noopAudit{}
	}
	return &Service{
		channels: channels, templates: templates, messages: messages,
		senders: senders, audit: audit,
		now: time.Now,
		maxAttempts: 1, baseBackoff: time.Minute,
	}
}

// ConfigureRetry 配置重试语义：maxAttempts 写入新建消息（含首次发送），
// baseBackoff 为指数退避基数。装配层在创建 worker 前调用；未调用时保持
// v1 语义（maxAttempts=1，无自动重试价值）。
func (s *Service) ConfigureRetry(maxAttempts int, baseBackoff time.Duration) {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	if baseBackoff <= 0 {
		baseBackoff = time.Minute
	}
	s.maxAttempts = maxAttempts
	s.baseBackoff = baseBackoff
}

// --- 通道管理 ---

// CreateChannelInput 通道创建输入。
type CreateChannelInput struct {
	Name           string
	ChannelType    string
	Endpoint       string
	SecretRef      string
	TimeoutSeconds int
	Description    string
}

func (s *Service) CreateChannel(ctx context.Context, input CreateChannelInput) (*domain.Channel, error) {
	channelType, err := domain.ParseChannelType(input.ChannelType)
	if err != nil {
		return nil, fmt.Errorf("invalid channel_type: %w", err)
	}
	timeout := input.TimeoutSeconds
	if timeout == 0 {
		timeout = 10
	}
	now := s.now()
	channel := &domain.Channel{
		ChannelID:      uuid.NewString(),
		Name:           strings.TrimSpace(input.Name),
		ChannelType:    channelType,
		Endpoint:       strings.TrimSpace(input.Endpoint),
		SecretRef:      strings.TrimSpace(input.SecretRef),
		Enabled:        true,
		TimeoutSeconds: timeout,
		Description:    input.Description,
		CreatedAt:      now, UpdatedAt: now,
	}
	if err := channel.Validate(); err != nil {
		return nil, err
	}
	if err := s.channels.Create(ctx, channel); err != nil {
		return nil, fmt.Errorf("create channel failed: %w", err)
	}
	s.audit.Record(ctx, "notification_channel_created", "notification_channel", channel.ChannelID, channel.Name)
	return channel, nil
}

// UpdateChannelInput 通道更新输入；Endpoint 空串表示保持原值（避免误清空凭据）。
type UpdateChannelInput struct {
	Name           string
	Endpoint       string
	SecretRef      string
	TimeoutSeconds int
	Description    string
}

func (s *Service) UpdateChannel(ctx context.Context, channelID string, input UpdateChannelInput) (*domain.Channel, error) {
	channel, err := s.requireChannel(ctx, channelID)
	if err != nil {
		return nil, err
	}
	if v := strings.TrimSpace(input.Name); v != "" {
		channel.Name = v
	}
	if v := strings.TrimSpace(input.Endpoint); v != "" {
		channel.Endpoint = v
	}
	if v := strings.TrimSpace(input.SecretRef); v != "" {
		channel.SecretRef = v
	}
	if input.TimeoutSeconds > 0 {
		channel.TimeoutSeconds = input.TimeoutSeconds
	}
	channel.Description = input.Description
	channel.UpdatedAt = s.now()
	if err := channel.Validate(); err != nil {
		return nil, err
	}
	if err := s.channels.Update(ctx, channel); err != nil {
		return nil, fmt.Errorf("update channel failed: %w", err)
	}
	s.audit.Record(ctx, "notification_channel_updated", "notification_channel", channel.ChannelID, channel.Name)
	return channel, nil
}

// SetChannelEnabled 幂等启停。
func (s *Service) SetChannelEnabled(ctx context.Context, channelID string, enabled bool) (*domain.Channel, error) {
	channel, err := s.requireChannel(ctx, channelID)
	if err != nil {
		return nil, err
	}
	if channel.Enabled == enabled {
		return channel, nil
	}
	channel.Enabled = enabled
	channel.UpdatedAt = s.now()
	if err := s.channels.Update(ctx, channel); err != nil {
		return nil, fmt.Errorf("update channel failed: %w", err)
	}
	action := "notification_channel_enabled"
	if !enabled {
		action = "notification_channel_disabled"
	}
	s.audit.Record(ctx, action, "notification_channel", channel.ChannelID, channel.Name)
	return channel, nil
}

func (s *Service) GetChannel(ctx context.Context, channelID string) (*domain.Channel, error) {
	return s.requireChannel(ctx, channelID)
}

func (s *Service) ListChannels(ctx context.Context, filter domain.ChannelFilter) pagination.Result[*domain.Channel] {
	items, total, err := s.channels.List(ctx, filter)
	if err != nil {
		return pagination.NewResult([]*domain.Channel{}, 0, pagination.Query{Page: filter.Page, PageSize: filter.PageSize})
	}
	return pagination.NewResult(items, total, pagination.Query{Page: filter.Page, PageSize: filter.PageSize})
}

func (s *Service) requireChannel(ctx context.Context, channelID string) (*domain.Channel, error) {
	channel, err := s.channels.GetByID(ctx, channelID)
	if err != nil {
		return nil, fmt.Errorf("query channel failed: %w", err)
	}
	if channel == nil {
		return nil, errors.New("channel not found")
	}
	return channel, nil
}

// --- 模板管理 ---

// SaveTemplateInput 模板创建/更新输入。
type SaveTemplateInput struct {
	Name          string
	ChannelType   string
	TitleTemplate string
	BodyTemplate  string
	Description   string
}

func (s *Service) CreateTemplate(ctx context.Context, input SaveTemplateInput) (*domain.Template, error) {
	channelType, err := domain.ParseChannelType(input.ChannelType)
	if err != nil {
		return nil, fmt.Errorf("invalid channel_type: %w", err)
	}
	now := s.now()
	tpl := &domain.Template{
		TemplateID:    uuid.NewString(),
		Name:          strings.TrimSpace(input.Name),
		ChannelType:   channelType,
		TitleTemplate: input.TitleTemplate,
		BodyTemplate:  input.BodyTemplate,
		Enabled:       true,
		Description:   input.Description,
		CreatedAt:     now, UpdatedAt: now,
	}
	if err := tpl.Validate(); err != nil {
		return nil, err
	}
	if err := s.templates.Create(ctx, tpl); err != nil {
		return nil, fmt.Errorf("create template failed: %w", err)
	}
	s.audit.Record(ctx, "notification_template_created", "notification_template", tpl.TemplateID, tpl.Name)
	return tpl, nil
}

func (s *Service) UpdateTemplate(ctx context.Context, templateID string, input SaveTemplateInput) (*domain.Template, error) {
	tpl, err := s.requireTemplate(ctx, templateID)
	if err != nil {
		return nil, err
	}
	if v := strings.TrimSpace(input.Name); v != "" {
		tpl.Name = v
	}
	if input.TitleTemplate != "" {
		tpl.TitleTemplate = input.TitleTemplate
	}
	if input.BodyTemplate != "" {
		tpl.BodyTemplate = input.BodyTemplate
	}
	tpl.Description = input.Description
	tpl.UpdatedAt = s.now()
	if err := tpl.Validate(); err != nil {
		return nil, err
	}
	if err := s.templates.Update(ctx, tpl); err != nil {
		return nil, fmt.Errorf("update template failed: %w", err)
	}
	s.audit.Record(ctx, "notification_template_updated", "notification_template", tpl.TemplateID, tpl.Name)
	return tpl, nil
}

// SetTemplateEnabled 幂等启停。
func (s *Service) SetTemplateEnabled(ctx context.Context, templateID string, enabled bool) (*domain.Template, error) {
	tpl, err := s.requireTemplate(ctx, templateID)
	if err != nil {
		return nil, err
	}
	if tpl.Enabled == enabled {
		return tpl, nil
	}
	tpl.Enabled = enabled
	tpl.UpdatedAt = s.now()
	if err := s.templates.Update(ctx, tpl); err != nil {
		return nil, fmt.Errorf("update template failed: %w", err)
	}
	s.audit.Record(ctx, "notification_template_toggled", "notification_template", tpl.TemplateID, tpl.Name)
	return tpl, nil
}

func (s *Service) GetTemplate(ctx context.Context, templateID string) (*domain.Template, error) {
	return s.requireTemplate(ctx, templateID)
}

func (s *Service) ListTemplates(ctx context.Context, filter domain.TemplateFilter) pagination.Result[*domain.Template] {
	items, total, err := s.templates.List(ctx, filter)
	if err != nil {
		return pagination.NewResult([]*domain.Template{}, 0, pagination.Query{Page: filter.Page, PageSize: filter.PageSize})
	}
	return pagination.NewResult(items, total, pagination.Query{Page: filter.Page, PageSize: filter.PageSize})
}

func (s *Service) requireTemplate(ctx context.Context, templateID string) (*domain.Template, error) {
	tpl, err := s.templates.GetByID(ctx, templateID)
	if err != nil {
		return nil, fmt.Errorf("query template failed: %w", err)
	}
	if tpl == nil {
		return nil, errors.New("template not found")
	}
	return tpl, nil
}
