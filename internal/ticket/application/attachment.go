package application

import (
	"context"
	"errors"
	"io"
	"path"
	"strings"

	"github.com/734965549/aiops/internal/ticket/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
)

// DefaultAttachmentMaxBytes 默认单附件上限 10MB（批次 X4；装配层可配）。
const DefaultAttachmentMaxBytes int64 = 10 << 20

// SetAttachmentStorage 注入附件存储端口与大小上限（可选注入；
// 未注入时上传/下载返回 503——配置默认空=功能关闭的诚实降级语义）。
func (s *Service) SetAttachmentStorage(storage domain.AttachmentStorage, maxBytes int64) {
	s.attachmentStorage = storage
	s.attachmentMaxBytes = maxBytes
	if s.attachmentMaxBytes <= 0 {
		s.attachmentMaxBytes = DefaultAttachmentMaxBytes
	}
}

// UploadAttachment 上传附件：流式写入本地存储后落元数据。
// closed 工单拒绝上传（412，与状态机终态语义一致）但历史附件仍可下载——
// 复盘证据可查阅口径与评论一致。元数据落库失败时尽力清理已写入文件，不残留孤儿。
func (s *Service) UploadAttachment(ctx context.Context, actor Actor, ticketID, filename, contentType string, reader io.Reader) (*domain.Attachment, error) {
	if s.attachmentStorage == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "ticket attachment storage is not configured")
	}
	ticket, err := s.repo.GetByID(ctx, strings.TrimSpace(ticketID))
	if err != nil {
		return nil, err
	}
	if ticket.Status.IsTerminal() {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "closed ticket rejects new attachment")
	}
	cleanName := path.Base(strings.TrimSpace(filename))
	if cleanName == "" || cleanName == "." || cleanName == "/" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "filename is required")
	}
	ext := strings.ToLower(path.Ext(cleanName))
	if !domain.AllowedAttachmentExtension(ext) {
		return nil, apperr.Newf(apperr.CodeInvalidArgument, "attachment extension %q is not allowed", ext)
	}

	attachmentID := uuid.NewString()
	// 存储相对路径以工单/附件 ID 组织，不带原始文件名——避免文件名注入路径语义。
	relPath := path.Join(ticket.TicketID, attachmentID+ext)
	written, err := s.attachmentStorage.Save(ctx, relPath, reader, s.attachmentMaxBytes)
	if err != nil {
		if errors.Is(err, domain.ErrAttachmentTooLarge) {
			return nil, apperr.New(apperr.CodePayloadTooLarge, "attachment exceeds size limit")
		}
		return nil, err
	}

	attachment := &domain.Attachment{
		AttachmentID: attachmentID, TicketID: ticket.TicketID,
		Filename: cleanName, ContentType: contentType, SizeBytes: written,
		StoragePath: relPath, UploaderID: actor.UserID, UploaderName: actor.DisplayName,
		CreatedAt: s.now().UTC(),
	}
	if err := s.repo.CreateAttachment(ctx, attachment); err != nil {
		// 元数据失败时清理文件本体，best-effort——清理失败只留孤儿文件不掩盖主错误。
		_ = s.attachmentStorage.Delete(ctx, relPath)
		return nil, err
	}
	s.recordAudit(ctx, "attachment_upload", ticket.TicketID, actor, map[string]any{
		"attachment_id": attachmentID, "filename": cleanName, "size_bytes": written,
	})
	return attachment, nil
}

// ListAttachments 附件列表（读权限即可——证据可见性与工单一致）。
func (s *Service) ListAttachments(ctx context.Context, ticketID string) ([]domain.Attachment, error) {
	if _, err := s.repo.GetByID(ctx, strings.TrimSpace(ticketID)); err != nil {
		return nil, err
	}
	return s.repo.ListAttachments(ctx, strings.TrimSpace(ticketID))
}

// OpenAttachment 打开附件文件流。closed 工单允许下载（复盘证据可查阅）。
// 调用方负责关闭返回的 reader。
func (s *Service) OpenAttachment(ctx context.Context, ticketID, attachmentID string) (*domain.Attachment, io.ReadCloser, error) {
	if s.attachmentStorage == nil {
		return nil, nil, apperr.New(apperr.CodeUnavailable, "ticket attachment storage is not configured")
	}
	attachment, err := s.attachmentForTicket(ctx, ticketID, attachmentID)
	if err != nil {
		return nil, nil, err
	}
	reader, err := s.attachmentStorage.Open(ctx, attachment.StoragePath)
	if err != nil {
		return nil, nil, err
	}
	return attachment, reader, nil
}

// DeleteAttachment 删除附件：uploader 本人或 write 权限持有者可删
// （canWrite 由 handler 经授权端口软校验注入）。元数据与文件本体双删，
// 文件删除失败不阻断——孤儿文件由运维清理，如实审计。
func (s *Service) DeleteAttachment(ctx context.Context, actor Actor, canWrite bool, ticketID, attachmentID string) error {
	if s.attachmentStorage == nil {
		return apperr.New(apperr.CodeUnavailable, "ticket attachment storage is not configured")
	}
	attachment, err := s.attachmentForTicket(ctx, ticketID, attachmentID)
	if err != nil {
		return err
	}
	if attachment.UploaderID != actor.UserID && !canWrite {
		return apperr.New(apperr.CodePermissionDenied, "only uploader or write permission holder can delete attachment")
	}
	if err := s.repo.DeleteAttachment(ctx, attachmentID); err != nil {
		return err
	}
	fileErr := s.attachmentStorage.Delete(ctx, attachment.StoragePath)
	s.recordAudit(ctx, "attachment_delete", ticketID, actor, map[string]any{
		"attachment_id": attachmentID, "filename": attachment.Filename,
		"file_removed": fileErr == nil,
	})
	return nil
}

// attachmentForTicket 取附件并校验归属——跨工单引用他人附件 ID 视为不存在，
// 不泄露附件存在的侧信道。
func (s *Service) attachmentForTicket(ctx context.Context, ticketID, attachmentID string) (*domain.Attachment, error) {
	attachment, err := s.repo.GetAttachment(ctx, strings.TrimSpace(attachmentID))
	if err != nil {
		return nil, err
	}
	if attachment.TicketID != strings.TrimSpace(ticketID) {
		return nil, domain.ErrAttachmentNotFound
	}
	return attachment, nil
}
