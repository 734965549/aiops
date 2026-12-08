package domain

import (
	"context"
	"errors"
	"io"
	"time"
)

var (
	ErrAttachmentNotFound   = errors.New("attachment not found")
	ErrAttachmentTooLarge   = errors.New("attachment exceeds size limit")
	ErrAttachmentTypeDenied = errors.New("attachment extension not allowed")
	ErrAttachmentDisabled   = errors.New("attachment storage is not configured")
)

// Attachment 附件元数据。文件本体由 AttachmentStorage 管理（v1 本地磁盘），
// StoragePath 为存储内相对路径——不是可对外暴露的文件系统路径。
type Attachment struct {
	AttachmentID string    `json:"attachment_id"`
	TicketID     string    `json:"ticket_id"`
	Filename     string    `json:"filename"`
	ContentType  string    `json:"content_type"`
	SizeBytes    int64     `json:"size_bytes"`
	StoragePath  string    `json:"-"`
	UploaderID   string    `json:"uploader_id"`
	UploaderName string    `json:"uploader_name"`
	CreatedAt    time.Time `json:"created_at"`
}

// AttachmentStorage 文件本体存储端口（domain 纯净接口，批次 X4）。
// v1 实现为本地磁盘：单实例语义——多实例部署/容器重建文件即失，
// 生产对象存储为后续切片；调用方不感知存储介质。
type AttachmentStorage interface {
	// Save 流式写入；relPath 由调用方按业务规则生成（含附件 ID 前缀），
	// 实现方必须防护路径逃逸并拒绝越过存储根目录的相对路径。
	Save(ctx context.Context, relPath string, reader io.Reader, maxBytes int64) (written int64, err error)
	// Open 按相对路径打开已存文件；不存在返回 ErrAttachmentNotFound 包装错误。
	Open(ctx context.Context, relPath string) (io.ReadCloser, error)
	// Delete 删除文件；不存在不视为错误（幂等）。
	Delete(ctx context.Context, relPath string) error
}

// AllowedAttachmentExtension 扩展名白名单：日志/文本/图片/压缩包——
// 运维取证场景常见类型；可执行文件与脚本一律拒绝。
func AllowedAttachmentExtension(ext string) bool {
	switch ext {
	case ".log", ".txt", ".md", ".csv", ".json", ".yaml", ".yml",
		".png", ".jpg", ".jpeg", ".gif", ".webp",
		".zip", ".tar", ".gz", ".tgz":
		return true
	}
	return false
}

// AttachmentRepository 附件元数据仓储端口。
type AttachmentRepository interface {
	CreateAttachment(ctx context.Context, a *Attachment) error
	GetAttachment(ctx context.Context, attachmentID string) (*Attachment, error)
	ListAttachments(ctx context.Context, ticketID string) ([]Attachment, error)
	DeleteAttachment(ctx context.Context, attachmentID string) error
}
