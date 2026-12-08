// Package infrastructure 提供工单附件本地磁盘存储实现（批次 X4）。
// 诚实边界：单实例语义——多实例部署各持副本不一致、容器重建文件即失；
// 生产对象存储为后续切片，接口已隔离介质差异。
package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/734965549/aiops/internal/ticket/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// LocalAttachmentStorage 本地磁盘附件存储。rootDir 之外的路径一律拒绝。
type LocalAttachmentStorage struct {
	rootDir string
}

// NewLocalAttachmentStorage rootDir 为空返回错误——装配层应保证配置非空才构造。
func NewLocalAttachmentStorage(rootDir string) (*LocalAttachmentStorage, error) {
	root := strings.TrimSpace(rootDir)
	if root == "" {
		return nil, fmt.Errorf("attachment storage root dir is empty")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve attachment root: %w", err)
	}
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return nil, fmt.Errorf("create attachment root: %w", err)
	}
	return &LocalAttachmentStorage{rootDir: abs}, nil
}

// resolveSafe 解析相对路径并防护逃逸：拒绝绝对路径、`..` 段与越出根目录的结果。
func (s *LocalAttachmentStorage) resolveSafe(relPath string) (string, error) {
	rel := strings.TrimSpace(relPath)
	// 跨平台一致拒绝：filepath.IsAbs 覆盖 Linux 绝对路径与 Windows 盘符/UNC；
	// 开头分隔符在 Windows 语义下是「当前盘根相对」虽 Joint 后不逃逸，但语义混淆统一拒绝；
	// VolumeName 非空覆盖 "C:evil" 盘符相对路径。
	if rel == "" || filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") || filepath.VolumeName(rel) != "" {
		return "", apperr.New(apperr.CodeInvalidArgument, "attachment path must be relative")
	}
	cleaned := filepath.Clean(rel)
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", apperr.New(apperr.CodeInvalidArgument, "attachment path escapes storage root")
	}
	full := filepath.Join(s.rootDir, cleaned)
	// Join 已 Clean；再校验前缀防符号链接层级的明显逃逸（非完整防 symlink 攻击，
	// 存储根目录权限 0750 + 服务账户隔离是部署侧防线，契约如实登记）。
	if full != s.rootDir && !strings.HasPrefix(full, s.rootDir+string(filepath.Separator)) {
		return "", apperr.New(apperr.CodeInvalidArgument, "attachment path escapes storage root")
	}
	return full, nil
}

// Save 流式写入，超过 maxBytes 时截断读取并返回 ErrAttachmentTooLarge——
// 已写入的半成品文件会被清理，不残留垃圾。
func (s *LocalAttachmentStorage) Save(_ context.Context, relPath string, reader io.Reader, maxBytes int64) (int64, error) {
	full, err := s.resolveSafe(relPath)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		return 0, fmt.Errorf("create attachment dir: %w", err)
	}
	tmp := full + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return 0, fmt.Errorf("create attachment file: %w", err)
	}
	written, copyErr := copyCapped(f, reader, maxBytes)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return written, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return written, fmt.Errorf("close attachment file: %w", closeErr)
	}
	// 原子 Rename 落位——下载方不会读到半成品。
	if err := os.Rename(tmp, full); err != nil {
		_ = os.Remove(tmp)
		return written, fmt.Errorf("finalize attachment file: %w", err)
	}
	return written, nil
}

// copyCapped 最多写 maxBytes+1 探测字节；超限返回 ErrAttachmentTooLarge。
func copyCapped(dst io.Writer, src io.Reader, maxBytes int64) (int64, error) {
	written, err := io.Copy(dst, io.LimitReader(src, maxBytes+1))
	if err != nil {
		return written, fmt.Errorf("write attachment: %w", err)
	}
	if written > maxBytes {
		return written, domain.ErrAttachmentTooLarge
	}
	return written, nil
}

func (s *LocalAttachmentStorage) Open(_ context.Context, relPath string) (io.ReadCloser, error) {
	full, err := s.resolveSafe(relPath)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(full)
	if errors.Is(err, os.ErrNotExist) {
		return nil, domain.ErrAttachmentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("open attachment: %w", err)
	}
	return f, nil
}

func (s *LocalAttachmentStorage) Delete(_ context.Context, relPath string) error {
	full, err := s.resolveSafe(relPath)
	if err != nil {
		return err
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete attachment: %w", err)
	}
	return nil
}
