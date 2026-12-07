package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/734965549/aiops/internal/notification/domain"
)

// ChannelRepository GORM 通道仓储。
type ChannelRepository struct {
	db *gorm.DB
}

func NewChannelRepository(db *gorm.DB) *ChannelRepository {
	return &ChannelRepository{db: db}
}

func (r *ChannelRepository) Create(ctx context.Context, channel *domain.Channel) error {
	return r.db.WithContext(ctx).Create(channelFromDomain(channel)).Error
}

func (r *ChannelRepository) Update(ctx context.Context, channel *domain.Channel) error {
	model := channelFromDomain(channel)
	return r.db.WithContext(ctx).
		Model(&ChannelModel{}).
		Where("channel_id = ?", channel.ChannelID).
		Updates(map[string]any{
			"name": model.Name, "channel_type": model.ChannelType,
			"endpoint": model.Endpoint, "secret_ref": model.SecretRef,
			"enabled": model.Enabled, "timeout_seconds": model.TimeoutSeconds,
			"description": model.Description, "updated_at": model.UpdatedAt,
		}).Error
}

func (r *ChannelRepository) GetByID(ctx context.Context, channelID string) (*domain.Channel, error) {
	var model ChannelModel
	err := r.db.WithContext(ctx).Where("channel_id = ?", channelID).First(&model).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return channelToDomain(&model), nil
}

func (r *ChannelRepository) List(ctx context.Context, filter domain.ChannelFilter) ([]*domain.Channel, int64, error) {
	query := r.db.WithContext(ctx).Model(&ChannelModel{})
	if filter.ChannelType != "" {
		query = query.Where("channel_type = ?", filter.ChannelType)
	}
	if filter.Enabled != nil {
		query = query.Where("enabled = ?", *filter.Enabled)
	}
	if kw := strings.TrimSpace(filter.Keyword); kw != "" {
		query = query.Where("name ILIKE ?", "%"+kw+"%")
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var models []ChannelModel
	page, pageSize := normalizePage(filter.Page, filter.PageSize)
	err := query.Order("created_at DESC").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Find(&models).Error
	if err != nil {
		return nil, 0, err
	}
	out := make([]*domain.Channel, 0, len(models))
	for i := range models {
		out = append(out, channelToDomain(&models[i]))
	}
	return out, total, nil
}

// TemplateRepository GORM 模板仓储。
type TemplateRepository struct {
	db *gorm.DB
}

func NewTemplateRepository(db *gorm.DB) *TemplateRepository {
	return &TemplateRepository{db: db}
}

func (r *TemplateRepository) Create(ctx context.Context, tpl *domain.Template) error {
	return r.db.WithContext(ctx).Create(templateFromDomain(tpl)).Error
}

func (r *TemplateRepository) Update(ctx context.Context, tpl *domain.Template) error {
	model := templateFromDomain(tpl)
	return r.db.WithContext(ctx).
		Model(&TemplateModel{}).
		Where("template_id = ?", tpl.TemplateID).
		Updates(map[string]any{
			"name": model.Name, "channel_type": model.ChannelType,
			"title_template": model.TitleTemplate, "body_template": model.BodyTemplate,
			"enabled": model.Enabled, "description": model.Description,
			"updated_at": model.UpdatedAt,
		}).Error
}

func (r *TemplateRepository) GetByID(ctx context.Context, templateID string) (*domain.Template, error) {
	var model TemplateModel
	err := r.db.WithContext(ctx).Where("template_id = ?", templateID).First(&model).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return templateToDomain(&model), nil
}

func (r *TemplateRepository) List(ctx context.Context, filter domain.TemplateFilter) ([]*domain.Template, int64, error) {
	query := r.db.WithContext(ctx).Model(&TemplateModel{})
	if filter.ChannelType != "" {
		query = query.Where("channel_type = ?", filter.ChannelType)
	}
	if filter.Enabled != nil {
		query = query.Where("enabled = ?", *filter.Enabled)
	}
	if kw := strings.TrimSpace(filter.Keyword); kw != "" {
		query = query.Where("name ILIKE ?", "%"+kw+"%")
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var models []TemplateModel
	page, pageSize := normalizePage(filter.Page, filter.PageSize)
	err := query.Order("created_at DESC").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Find(&models).Error
	if err != nil {
		return nil, 0, err
	}
	out := make([]*domain.Template, 0, len(models))
	for i := range models {
		out = append(out, templateToDomain(&models[i]))
	}
	return out, total, nil
}

// MessageRepository GORM 发送记录仓储。
type MessageRepository struct {
	db *gorm.DB
}

func NewMessageRepository(db *gorm.DB) *MessageRepository {
	return &MessageRepository{db: db}
}

func (r *MessageRepository) Create(ctx context.Context, message *domain.Message) error {
	return r.db.WithContext(ctx).Create(messageFromDomain(message)).Error
}

func (r *MessageRepository) Update(ctx context.Context, message *domain.Message) error {
	return r.db.WithContext(ctx).
		Model(&MessageModel{}).
		Where("message_id = ?", message.MessageID).
		Updates(map[string]any{
			"status": string(message.Status), "attempts": message.Attempts,
			"last_error": message.LastError, "sent_at": message.SentAt,
			"updated_at": message.UpdatedAt,
		}).Error
}

func (r *MessageRepository) GetByID(ctx context.Context, messageID string) (*domain.Message, error) {
	var model MessageModel
	err := r.db.WithContext(ctx).Where("message_id = ?", messageID).First(&model).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return messageToDomain(&model), nil
}

// ListFailedForRetry 取 failed 且 attempts 未达上限的记录，最老失败优先。
func (r *MessageRepository) ListFailedForRetry(ctx context.Context, limit int) ([]*domain.Message, error) {
	if limit <= 0 {
		limit = 20
	}
	var models []MessageModel
	err := r.db.WithContext(ctx).
		Where("status = ?", string(domain.MessageStatusFailed)).
		Where("attempts < max_attempts").
		Order("updated_at asc").
		Limit(limit).
		Find(&models).Error
	if err != nil {
		return nil, err
	}
	out := make([]*domain.Message, 0, len(models))
	for i := range models {
		out = append(out, messageToDomain(&models[i]))
	}
	return out, nil
}

// MarkPendingIfFailed 条件重置失败记录为 pending；并发下只有一个调用方获胜。
func (r *MessageRepository) MarkPendingIfFailed(ctx context.Context, messageID string, now time.Time) (bool, error) {
	res := r.db.WithContext(ctx).
		Model(&MessageModel{}).
		Where("message_id = ? AND status = ?", messageID, string(domain.MessageStatusFailed)).
		Updates(map[string]any{"status": string(domain.MessageStatusPending), "updated_at": now})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

func (r *MessageRepository) List(ctx context.Context, filter domain.MessageFilter) ([]*domain.Message, int64, error) {
	query := r.db.WithContext(ctx).Model(&MessageModel{})
	if filter.ChannelID != "" {
		query = query.Where("channel_id = ?", filter.ChannelID)
	}
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	if filter.SourceType != "" {
		query = query.Where("source_type = ?", filter.SourceType)
	}
	if filter.SourceID != "" {
		query = query.Where("source_id = ?", filter.SourceID)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var models []MessageModel
	page, pageSize := normalizePage(filter.Page, filter.PageSize)
	err := query.Order("created_at DESC").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Find(&models).Error
	if err != nil {
		return nil, 0, err
	}
	out := make([]*domain.Message, 0, len(models))
	for i := range models {
		out = append(out, messageToDomain(&models[i]))
	}
	return out, total, nil
}

func normalizePage(page, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	return page, pageSize
}
