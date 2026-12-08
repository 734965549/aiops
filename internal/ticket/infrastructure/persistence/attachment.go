package persistence

import (
	"context"
	"errors"
	"time"

	"github.com/734965549/aiops/internal/ticket/domain"
	"gorm.io/gorm"
)

type attachmentModel struct {
	ID           uint64    `gorm:"column:id;primaryKey"`
	AttachmentID string    `gorm:"column:attachment_id"`
	TicketID     string    `gorm:"column:ticket_id"`
	Filename     string    `gorm:"column:filename"`
	ContentType  string    `gorm:"column:content_type"`
	SizeBytes    int64     `gorm:"column:size_bytes"`
	StoragePath  string    `gorm:"column:storage_path"`
	UploaderID   string    `gorm:"column:uploader_id"`
	UploaderName string    `gorm:"column:uploader_name"`
	CreatedAt    time.Time `gorm:"column:created_at"`
	UpdatedAt    time.Time `gorm:"column:updated_at"`
}

func (attachmentModel) TableName() string { return "ticket_attachment" }

func toAttachmentDomain(m *attachmentModel) *domain.Attachment {
	return &domain.Attachment{
		AttachmentID: m.AttachmentID, TicketID: m.TicketID,
		Filename: m.Filename, ContentType: m.ContentType, SizeBytes: m.SizeBytes,
		StoragePath: m.StoragePath, UploaderID: m.UploaderID, UploaderName: m.UploaderName,
		CreatedAt: m.CreatedAt,
	}
}

// CreateAttachment 附件元数据落库（批次 X4）。
func (r *Repository) CreateAttachment(ctx context.Context, a *domain.Attachment) error {
	m := &attachmentModel{
		AttachmentID: a.AttachmentID, TicketID: a.TicketID,
		Filename: a.Filename, ContentType: a.ContentType, SizeBytes: a.SizeBytes,
		StoragePath: a.StoragePath, UploaderID: a.UploaderID, UploaderName: a.UploaderName,
		CreatedAt: nowUTC(), UpdatedAt: nowUTC(),
	}
	return r.db.WithContext(ctx).Create(m).Error
}

func (r *Repository) GetAttachment(ctx context.Context, attachmentID string) (*domain.Attachment, error) {
	var m attachmentModel
	err := r.db.WithContext(ctx).Where("attachment_id = ?", attachmentID).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrAttachmentNotFound
	}
	if err != nil {
		return nil, err
	}
	return toAttachmentDomain(&m), nil
}

func (r *Repository) ListAttachments(ctx context.Context, ticketID string) ([]domain.Attachment, error) {
	var rows []attachmentModel
	if err := r.db.WithContext(ctx).Where("ticket_id = ?", ticketID).Order("created_at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Attachment, 0, len(rows))
	for i := range rows {
		out = append(out, *toAttachmentDomain(&rows[i]))
	}
	return out, nil
}

func (r *Repository) DeleteAttachment(ctx context.Context, attachmentID string) error {
	res := r.db.WithContext(ctx).Where("attachment_id = ?", attachmentID).Delete(&attachmentModel{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrAttachmentNotFound
	}
	return nil
}
