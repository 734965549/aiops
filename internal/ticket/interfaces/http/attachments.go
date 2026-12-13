package http

import (
	"net/http"
	"errors"
	"context"
	"regexp"
	"mime/multipart"
	"strings"

	apperr "github.com/734965549/aiops/pkg/errors"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	"github.com/gin-gonic/gin"
)

// attachmentWriteChecker 删除附件的 write 权限软校验端口（批次 X4）——
// 路由基线为 read（证据可见性口径），删除放行条件是 uploader 本人或 write 持有者。
type attachmentWriteChecker interface {
	CheckWrite(ctx context.Context, userID string) (bool, error)
}

// SetAttachmentWriteChecker 注入删除权限软校验端口（由装配层经 registrar 接入授权链）。
func (h *Handler) SetAttachmentWriteChecker(checker attachmentWriteChecker) {
	h.attachmentChecker = checker
}

// UploadAttachment POST /api/tickets/:id/attachments —— multipart 上传（write 权限）。
// 表单字段 file 必传；大小/类型限制在 application 层判定，此处只做绑定与流式转交。
func (h *Handler) UploadAttachment(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	fileHeader, err := c.FormFile("file")
	if err != nil {
		// 批次 X8：全局 RequestBodyLimit 截断时 ParseMultipartForm 返回
		// MaxBytesError——按"过大"413 语义而非笼统 400（活体验收发现）。
		if isBodyTooLarge(err) {
			httpx.Fail(c, apperr.New(apperr.CodePayloadTooLarge, "request body too large"))
			return
		}
		httpx.Fail(c, apperr.New(apperr.CodeInvalidArgument, "multipart field \"file\" is required"))
		return
	}
	f, err := fileHeader.Open()
	if err != nil {
		httpx.Fail(c, apperr.New(apperr.CodeInvalidArgument, "cannot read uploaded file"))
		return
	}
	defer f.Close()
	attachment, err := h.svc.UploadAttachment(c.Request.Context(), actorFromContext(c),
		c.Param("id"), rawMultipartFilename(fileHeader), fileHeader.Header.Get("Content-Type"), f)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, attachment)
}

// rawMultipartFilename 取 multipart 原始文件名（批次 X9，活体验收修复）：
// fileHeader.Filename 已被 Go multipart 包 filepath.Base 清洗——`../../x.log` 到 handler 已是 `x.log`，
// 直接校验它是死代码。契约语义是拒绝含分隔符的输入，必须读 Content-Disposition 的原始 filename 参数。
// 注意不能用 mime.ParseMediaType：quoted-string 按 RFC 2045 反转义，反斜杠会被当作转义符吃掉，
// Windows 风格 `..\..\x.log` 会被静默抹平为平名——必须是未经反转义的原始扫描。
// 通过校验的名字不含任何分隔符，与反转义结果一致，不扩大接受面；扫描失败退回 fileHeader.Filename。
var multipartFilenameRe = regexp.MustCompile(`(?i)(?:^|;)\s*filename\s*=\s*(?:"((?:[^"\\]|\\.)*)"|([^;\s]+))`)

func rawMultipartFilename(fh *multipart.FileHeader) string {
	if fh == nil {
		return ""
	}
	disposition := fh.Header.Get("Content-Disposition")
	if disposition == "" {
		return fh.Filename
	}
	m := multipartFilenameRe.FindStringSubmatch(disposition)
	if m == nil {
		return fh.Filename
	}
	if m[1] != "" {
		return m[1]
	}
	if m[2] != "" {
		return m[2]
	}
	return fh.Filename
}

// ListAttachments GET /api/tickets/:id/attachments —— 附件列表（read 权限）。
func (h *Handler) ListAttachments(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	items, err := h.svc.ListAttachments(c.Request.Context(), c.Param("id"), c.GetString(middleware.CtxKeyUserID))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"items": items})
}

// DownloadAttachment GET /api/tickets/:id/attachments/:attachment_id/download ——
// 流式下载（read 权限；closed 工单仍允许，复盘证据可查阅）。
func (h *Handler) DownloadAttachment(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	attachment, reader, err := h.svc.OpenAttachment(c.Request.Context(), c.Param("id"), c.Param("attachment_id"), c.GetString(middleware.CtxKeyUserID))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	defer reader.Close()
	contentType := attachment.ContentType
	if strings.TrimSpace(contentType) == "" {
		contentType = "application/octet-stream"
	}
	c.Header("Content-Disposition", "attachment; filename*=UTF-8''"+encodeRFC5987(attachment.Filename))
	c.DataFromReader(200, attachment.SizeBytes, contentType, reader, nil)
}

// DeleteAttachment DELETE /api/tickets/:id/attachments/:attachment_id ——
// 删除（read 基线路由 + uploader 或 write 软校验，契约口径）。
func (h *Handler) DeleteAttachment(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	actor := actorFromContext(c)
	canWrite := false
	if h.attachmentChecker != nil {
		// 软校验失败（授权服务异常）按无权限处理——不误放行，错误细节不落响应。
		if allowed, err := h.attachmentChecker.CheckWrite(c.Request.Context(), actor.UserID); err == nil {
			canWrite = allowed
		}
	}
	if err := h.svc.DeleteAttachment(c.Request.Context(), actor, canWrite, c.Param("id"), c.Param("attachment_id")); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"deleted": true})
}

// encodeRFC5987 文件名按 RFC 5987 百分号编码——中文名下载不乱码，
// 不放入原始字节避免 header 注入。
func encodeRFC5987(name string) string {
	var b strings.Builder
	for _, r := range []byte(name) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '-' || r == '.' || r == '_' || r == '~' {
			b.WriteByte(r)
		} else {
			const hex = "0123456789ABCDEF"
			b.WriteByte('%')
			b.WriteByte(hex[r>>4])
			b.WriteByte(hex[r&0x0F])
		}
	}
	return b.String()
}

// isBodyTooLarge 判定表单解析错误是否源于请求体超限截断。
func isBodyTooLarge(err error) bool {
	if err == nil {
		return false
	}
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		return true
	}
	return strings.Contains(err.Error(), "request body too large")
}
