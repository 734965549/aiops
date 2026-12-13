package application

import (
	"fmt"
	"net/http"
	apperr "github.com/734965549/aiops/pkg/errors"
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ticket/domain"
)

// memStorage 内存附件存储：记录写入内容，模拟路径逃逸拒绝语义由真实实现单测覆盖。
type memStorage struct {
	files   map[string][]byte
	saveErr error
}

func newMemStorage() *memStorage { return &memStorage{files: map[string][]byte{}} }

func (m *memStorage) Save(_ context.Context, relPath string, reader io.Reader, maxBytes int64) (int64, error) {
	if m.saveErr != nil {
		return 0, m.saveErr
	}
	data, err := io.ReadAll(io.LimitReader(reader, maxBytes+1))
	if err != nil {
		return 0, err
	}
	if int64(len(data)) > maxBytes {
		return int64(len(data)), domain.ErrAttachmentTooLarge
	}
	m.files[relPath] = data
	return int64(len(data)), nil
}

func (m *memStorage) Open(_ context.Context, relPath string) (io.ReadCloser, error) {
	data, ok := m.files[relPath]
	if !ok {
		return nil, domain.ErrAttachmentNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (m *memStorage) Delete(_ context.Context, relPath string) error {
	delete(m.files, relPath)
	return nil
}

func newAttachmentSvc() (*Service, *memRepo, *memAudit, *memStorage) {
	repo := newMemRepo()
	audit := &memAudit{}
	storage := newMemStorage()
	svc := NewService(repo)
	svc.SetAuditRecorder(audit)
	svc.SetAttachmentStorage(storage, DefaultAttachmentMaxBytes)
	return svc, repo, audit, storage
}

func TestUploadAttachmentHappyPath(t *testing.T) {
	svc, _, audit, storage := newAttachmentSvc()
	ticket := createTestTicket(t, svc)
	ctx := context.Background()

	a, err := svc.UploadAttachment(ctx, testActor(), ticket.TicketID, "evidence.log", "text/plain", strings.NewReader("log body"))
	if err != nil {
		t.Fatalf("upload failed: %v", err)
	}
	if a.SizeBytes != int64(len("log body")) {
		t.Fatalf("size mismatch: %d", a.SizeBytes)
	}
	// 存储路径不含原始文件名（防注入），以工单/附件 ID 组织。
	if strings.Contains(a.StoragePath, "evidence") {
		t.Fatalf("storage path must not embed original filename: %s", a.StoragePath)
	}
	if !strings.HasPrefix(a.StoragePath, ticket.TicketID+"/") {
		t.Fatalf("storage path must be ticket-scoped: %s", a.StoragePath)
	}
	if len(storage.files) != 1 {
		t.Fatalf("file body must be stored: %v", storage.files)
	}
	found := false
	for _, e := range audit.entries {
		if e.Action == "attachment_upload" {
			found = true
		}
	}
	if !found {
		t.Fatal("attachment_upload audit missing")
	}
}

func TestUploadAttachmentClosedTicketRejected(t *testing.T) {
	svc, _, _, _ := newAttachmentSvc()
	ticket := createTestTicket(t, svc)
	ctx := context.Background()
	if _, err := svc.Transition(ctx, testActor(), ticket.TicketID, "in_progress"); err != nil {
		t.Fatalf("transition: %v", err)
	}
	if _, err := svc.Transition(ctx, testActor(), ticket.TicketID, "resolved"); err != nil {
		t.Fatalf("transition: %v", err)
	}
	if _, err := svc.Transition(ctx, testActor(), ticket.TicketID, "closed"); err != nil {
		t.Fatalf("transition: %v", err)
	}
	if _, err := svc.UploadAttachment(ctx, testActor(), ticket.TicketID, "a.log", "text/plain", strings.NewReader("x")); err == nil {
		t.Fatal("closed ticket must reject upload")
	}
}

func TestUploadAttachmentTypeWhitelist(t *testing.T) {
	svc, _, _, _ := newAttachmentSvc()
	ticket := createTestTicket(t, svc)
	ctx := context.Background()
	if _, err := svc.UploadAttachment(ctx, testActor(), ticket.TicketID, "evil.exe", "application/octet-stream", strings.NewReader("x")); err == nil {
		t.Fatal("exe must be rejected")
	}
	if _, err := svc.UploadAttachment(ctx, testActor(), ticket.TicketID, "run.sh", "text/x-sh", strings.NewReader("x")); err == nil {
		t.Fatal("shell script must be rejected")
	}
	if _, err := svc.UploadAttachment(ctx, testActor(), ticket.TicketID, "shot.PNG", "image/png", strings.NewReader("x")); err != nil {
		t.Fatalf("uppercase png ext must pass (case-insensitive): %v", err)
	}
}

func TestUploadAttachmentSizeLimit(t *testing.T) {
	repo := newMemRepo()
	storage := newMemStorage()
	svc := NewService(repo)
	svc.SetAttachmentStorage(storage, 8) // 8 字节上限
	ticket := createTestTicket(t, svc)
	if _, err := svc.UploadAttachment(context.Background(), testActor(), ticket.TicketID, "a.log", "text/plain", strings.NewReader("0123456789")); err == nil {
		t.Fatal("oversize must be rejected")
	}
}

func TestUploadAttachmentStorageNotConfigured(t *testing.T) {
	svc := NewService(newMemRepo())
	ticket := createTestTicket(t, svc)
	if _, err := svc.UploadAttachment(context.Background(), testActor(), ticket.TicketID, "a.log", "text/plain", strings.NewReader("x")); err == nil {
		t.Fatal("nil storage must fail with unavailable")
	}
}

func TestDeleteAttachmentUploaderOrWrite(t *testing.T) {
	svc, _, _, _ := newAttachmentSvc()
	ticket := createTestTicket(t, svc)
	ctx := context.Background()
	uploader := testActor()
	a, err := svc.UploadAttachment(ctx, uploader, ticket.TicketID, "a.log", "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}

	// 非上传者且无 write 权限拒绝。
	stranger := Actor{UserID: "other-user", DisplayName: "Other"}
	if err := svc.DeleteAttachment(ctx, stranger, false, ticket.TicketID, a.AttachmentID); err == nil {
		t.Fatal("stranger without write must be rejected")
	}
	// 非上传者但有 write 权限放行。
	if err := svc.DeleteAttachment(ctx, stranger, true, ticket.TicketID, a.AttachmentID); err != nil {
		t.Fatalf("write holder must pass: %v", err)
	}

	// 重新上传后，上传者本人无 write 也可删。
	a2, err := svc.UploadAttachment(ctx, uploader, ticket.TicketID, "b.log", "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatalf("re-upload: %v", err)
	}
	if err := svc.DeleteAttachment(ctx, uploader, false, ticket.TicketID, a2.AttachmentID); err != nil {
		t.Fatalf("uploader must pass without write: %v", err)
	}
}

func TestAttachmentCrossTicketHidden(t *testing.T) {
	svc, _, _, _ := newAttachmentSvc()
	ticket := createTestTicket(t, svc)
	other := createTestTicket(t, svc)
	ctx := context.Background()
	a, err := svc.UploadAttachment(ctx, testActor(), ticket.TicketID, "a.log", "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	// 用 other 工单 ID 引用 ticket 的附件——视为不存在，不泄露侧信道。
	if _, _, err := svc.OpenAttachment(ctx, other.TicketID, a.AttachmentID, "u1"); err == nil {
		t.Fatal("cross-ticket attachment reference must be hidden")
	}
}

func TestOpenAttachmentClosedTicketAllowed(t *testing.T) {
	svc, _, _, _ := newAttachmentSvc()
	ticket := createTestTicket(t, svc)
	ctx := context.Background()
	a, err := svc.UploadAttachment(ctx, testActor(), ticket.TicketID, "a.log", "text/plain", strings.NewReader("body"))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	for _, target := range []string{"in_progress", "resolved", "closed"} {
		if _, err := svc.Transition(ctx, testActor(), ticket.TicketID, target); err != nil {
			t.Fatalf("transition %s: %v", target, err)
		}
	}
	// closed 后下载仍允许（复盘证据可查阅）。
	att, reader, err := svc.OpenAttachment(ctx, ticket.TicketID, a.AttachmentID, "u1")
	if err != nil {
		t.Fatalf("closed ticket download must be allowed: %v", err)
	}
	defer reader.Close()
	data, _ := io.ReadAll(reader)
	if string(data) != "body" || att.Filename != "a.log" {
		t.Fatalf("download content mismatch: %q", data)
	}
}

// 批次 X8：活体验收发现的缺陷回归——路径分隔符文件名拒绝（不再静默归一化）。
func TestUploadAttachmentRejectsPathSeparators(t *testing.T) {
	svc, _, _, _ := newAttachmentSvc()
	ticket := createTestTicket(t, svc)
	for _, name := range []string{"../../x.log", `..\..\x.log`, "a/b.log", "/abs/x.log", `C:\tmp\x.log`} {
		_, err := svc.UploadAttachment(context.Background(), testActor(), ticket.TicketID, name, "text/plain", strings.NewReader("x"))
		if err == nil {
			t.Fatalf("filename %q must be rejected", name)
		}
		if apperr.CodeOf(err) != apperr.CodeInvalidArgument {
			t.Fatalf("filename %q error code = %s, want INVALID_ARGUMENT", name, apperr.CodeOf(err))
		}
	}
	// 合法纯文件名不受影响
	if _, err := svc.UploadAttachment(context.Background(), testActor(), ticket.TicketID, "plain-name.log", "text/plain", strings.NewReader("x")); err != nil {
		t.Fatalf("plain filename must be accepted: %v", err)
	}
}

// 批次 X8：请求体截断错误链（全局 RequestBodyLimit）按 413 语义而非 500。
func TestUploadAttachmentBodyTruncationMaps413(t *testing.T) {
	svc, _, _, storage := newAttachmentSvc()
	ticket := createTestTicket(t, svc)
	storage.saveErr = fmt.Errorf("write attachment: %w", &http.MaxBytesError{Limit: 1024})
	_, err := svc.UploadAttachment(context.Background(), testActor(), ticket.TicketID, "a.log", "text/plain", strings.NewReader("x"))
	if err == nil {
		t.Fatal("expected error")
	}
	if apperr.CodeOf(err) != apperr.CodePayloadTooLarge {
		t.Fatalf("truncated body error code = %s, want PAYLOAD_TOO_LARGE", apperr.CodeOf(err))
	}
}

// 批次 X8：哨兵错误翻译——not found/invalid category 不再 500。
func TestTicketErrorMapping(t *testing.T) {
	if got := apperr.CodeOf(mapError(domain.ErrNotFound)); got != apperr.CodeNotFound {
		t.Fatalf("ErrNotFound code = %s, want NOT_FOUND", got)
	}
	if got := apperr.CodeOf(mapError(domain.ErrAttachmentNotFound)); got != apperr.CodeNotFound {
		t.Fatalf("ErrAttachmentNotFound code = %s, want NOT_FOUND", got)
	}
	if got := apperr.CodeOf(mapError(domain.ErrInvalidCategory)); got != apperr.CodeInvalidArgument {
		t.Fatalf("ErrInvalidCategory code = %s, want INVALID_ARGUMENT", got)
	}
	if got := apperr.CodeOf(mapError(domain.ErrInvalidTransition)); got != apperr.CodeFailedPrecondition {
		t.Fatalf("ErrInvalidTransition code = %s, want FAILED_PRECONDITION（e2e-ticket 既有 412 期望）", got)
	}
	// 已类型化错误原样透传不被降级
	typed := apperr.New(apperr.CodeUnavailable, "x")
	if got := apperr.CodeOf(mapError(typed)); got != apperr.CodeUnavailable {
		t.Fatalf("typed error must pass through, got %s", got)
	}
}
