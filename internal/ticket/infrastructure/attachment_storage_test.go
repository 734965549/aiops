package infrastructure

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ticket/domain"
)

func newTestStorage(t *testing.T) *LocalAttachmentStorage {
	t.Helper()
	s, err := NewLocalAttachmentStorage(t.TempDir())
	if err != nil {
		t.Fatalf("storage init: %v", err)
	}
	return s
}

func TestStorageSaveOpenRoundTrip(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	n, err := s.Save(ctx, "ticket-1/att-1.log", strings.NewReader("content"), 1024)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if n != 7 {
		t.Fatalf("written mismatch: %d", n)
	}
	r, err := s.Open(ctx, "ticket-1/att-1.log")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer r.Close()
	data, _ := io.ReadAll(r)
	if string(data) != "content" {
		t.Fatalf("round trip mismatch: %q", data)
	}
}

func TestStoragePathEscapeRejected(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	cases := []string{
		"../evil.log",
		"../../etc/passwd",
		"ticket/../../evil.log",
		"/abs/path.log",
		"..",
		"",
	}
	for _, rel := range cases {
		if _, err := s.Save(ctx, rel, strings.NewReader("x"), 1024); err == nil {
			t.Fatalf("escape path %q must be rejected on save", rel)
		}
		if _, err := s.Open(ctx, rel); err == nil {
			t.Fatalf("escape path %q must be rejected on open", rel)
		}
	}
}

func TestStorageSizeCapCleansPartialFile(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	if _, err := s.Save(ctx, "a/big.log", strings.NewReader("0123456789ABCDEF"), 8); err == nil {
		t.Fatal("oversize must fail")
	}
	// 半成品必须清理——再次打开应不存在。
	if _, err := s.Open(ctx, "a/big.log"); err == nil {
		t.Fatal("partial file must be cleaned after oversize rejection")
	}
	// .part 临时文件也不应残留。
	if _, err := s.Open(ctx, "a/big.log.part"); err == nil {
		t.Fatal("temp .part file must not remain")
	}
}

func TestStorageExactSizeAllowed(t *testing.T) {
	s := newTestStorage(t)
	if n, err := s.Save(context.Background(), "exact.log", strings.NewReader("12345678"), 8); err != nil || n != 8 {
		t.Fatalf("exact-size write must pass: n=%d err=%v", n, err)
	}
}

func TestStorageDeleteIdempotent(t *testing.T) {
	s := newTestStorage(t)
	ctx := context.Background()
	// 删除不存在文件不报错（幂等）。
	if err := s.Delete(ctx, "never-existed.log"); err != nil {
		t.Fatalf("delete missing must be idempotent: %v", err)
	}
	if _, err := s.Save(ctx, "d.log", strings.NewReader("x"), 100); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := s.Delete(ctx, "d.log"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := s.Open(ctx, "d.log"); err == nil {
		t.Fatal("deleted file must not open")
	}
}

func TestStorageOpenMissingMapsNotFound(t *testing.T) {
	s := newTestStorage(t)
	_, err := s.Open(context.Background(), "missing.log")
	if err == nil || !strings.Contains(err.Error(), domain.ErrAttachmentNotFound.Error()) {
		t.Fatalf("missing file must map to ErrAttachmentNotFound, got: %v", err)
	}
}
