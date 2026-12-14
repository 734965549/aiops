package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/identity/domain"
	"github.com/734965549/aiops/internal/identity/infrastructure/totp"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// MFASecretCipher TOTP 秘密加解密端口：装配层用 integration credential vault 同一
// 平台密钥适配（契约 §10.2）；秘密明文只存在于校验/登记内存路径，不落日志。
type MFASecretCipher interface {
	EncryptString(plaintext string) ([]byte, error)
	DecryptString(ciphertext []byte) (string, error)
}

// MFAAuditRecorder MFA 管理操作审计端口（实现侧写认证审计/操作审计，码本体不入 payload）。
type MFAAuditRecorder interface {
	RecordMFAEvent(ctx context.Context, event MFAuditEvent) error
}

// MFAuditEvent 一条 MFA 审计事件。
type MFAuditEvent struct {
	UserID   string // 操作目标用户
	ActorID  string // 操作者（自助操作与 user 相同；管理员重置时不同）
	Action   string // enroll/confirm/disable/regenerate/reset
	Result   string // success/failure
	CodeKind string // totp/backup（无码操作为空）
}

// NoopMFAAuditRecorder 空实现（装配未启用审计时兜底）。
type NoopMFAAuditRecorder struct{}

func (NoopMFAAuditRecorder) RecordMFAEvent(context.Context, MFAuditEvent) error { return nil }

// MFAStatusView 用户可见的 MFA 状态（契约 §10.4 status 端点）。
type MFAStatusView struct {
	Enabled               bool   `json:"enabled"`
	EnabledAt             int64  `json:"enabled_at,omitempty"`
	BackupCodesRemaining  int    `json:"backup_codes_remaining"`
}

// MFAEnrollResult enrollment 响应：秘密仅此一次返回（扫码/手输）。
type MFAEnrollResult struct {
	SecretBase32 string `json:"secret_base32"`
	OtpauthURL   string `json:"otpauth_url"`
}

// MFAService MFA 管理用例（契约 §10.4-10.6）。
type MFAService struct {
	mfa    domain.UserMFARepository
	cipher MFASecretCipher
	audit  MFAAuditRecorder
	now    func() time.Time
}

func NewMFAService(mfa domain.UserMFARepository, cipher MFASecretCipher, audit MFAAuditRecorder) *MFAService {
	if audit == nil {
		audit = NoopMFAAuditRecorder{}
	}
	return &MFAService{mfa: mfa, cipher: cipher, audit: audit, now: time.Now}
}

func (s *MFAService) configured() error {
	if s == nil || s.mfa == nil || s.cipher == nil {
		return apperr.New(apperr.CodeUnavailable, "mfa service is not configured")
	}
	return nil
}

// GetStatus 查询当前用户 MFA 状态。
func (s *MFAService) GetStatus(ctx context.Context, userID string) (*MFAStatusView, error) {
	if err := s.configured(); err != nil {
		return nil, err
	}
	row, err := s.mfa.GetByUserID(ctx, userID)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "load mfa state failed")
	}
	view := &MFAStatusView{}
	if row == nil || row.Status != domain.MFAStatusEnabled {
		return view, nil
	}
	view.Enabled = true
	if row.EnabledAt != nil {
		view.EnabledAt = row.EnabledAt.Unix()
	}
	remaining, err := s.mfa.CountUnusedBackupCodes(ctx, userID)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "count backup codes failed")
	}
	view.BackupCodesRemaining = remaining
	return view, nil
}

// Enroll 生成新秘密并写 pending；已启用时拒绝（必须先 disable），pending 可重复覆盖。
func (s *MFAService) Enroll(ctx context.Context, userID, username, issuer string) (*MFAEnrollResult, error) {
	if err := s.configured(); err != nil {
		return nil, err
	}
	row, err := s.mfa.GetByUserID(ctx, userID)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "load mfa state failed")
	}
	if row != nil && row.Status == domain.MFAStatusEnabled {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "mfa already enabled; disable before re-enrollment")
	}
	secret, err := totp.GenerateSecret()
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "generate totp secret failed")
	}
	ciphertext, err := s.cipher.EncryptString(secret)
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "encrypt totp secret failed")
	}
	if err := s.mfa.UpsertPending(ctx, &domain.UserMFA{
		UserID:              userID,
		Status:              domain.MFAStatusPending,
		TOTPSecretEncrypted: ciphertext,
	}); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "persist mfa enrollment failed")
	}
	s.recordEvent(ctx, MFAuditEvent{UserID: userID, ActorID: userID, Action: "enroll", Result: "success"})
	if issuer == "" {
		issuer = "aiops"
	}
	label := issuer + ":" + username
	url := "otpauth://totp/" + label + "?secret=" + secret + "&issuer=" + issuer
	return &MFAEnrollResult{SecretBase32: secret, OtpauthURL: url}, nil
}

// Confirm 验证 pending 秘密的 TOTP 并启用，签发 10 个备份码（明文仅此一次返回）。
func (s *MFAService) Confirm(ctx context.Context, userID, code string) ([]string, error) {
	if err := s.configured(); err != nil {
		return nil, err
	}
	row, secret, err := s.loadSecret(ctx, userID)
	if err != nil {
		return nil, err
	}
	if row == nil || row.Status != domain.MFAStatusPending {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "no pending mfa enrollment")
	}
	if !totp.Verify(secret, strings.TrimSpace(code), s.now().Unix()) {
		s.recordEvent(ctx, MFAuditEvent{UserID: userID, ActorID: userID, Action: "confirm", Result: "failure", CodeKind: "totp"})
		return nil, apperr.New(apperr.CodeUnauthenticated, "invalid verification code")
	}
	if err := s.mfa.MarkEnabled(ctx, userID, s.now()); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "enable mfa failed")
	}
	codes, hashes, err := generateBackupCodePair()
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "generate backup codes failed")
	}
	if err := s.mfa.ReplaceBackupCodes(ctx, userID, hashes); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "persist backup codes failed")
	}
	s.recordEvent(ctx, MFAuditEvent{UserID: userID, ActorID: userID, Action: "confirm", Result: "success", CodeKind: "totp"})
	return codes, nil
}

// Disable 验证 TOTP 或备份码后关闭 MFA 并清空秘密与全部备份码（证明持有才允许关闭）。
func (s *MFAService) Disable(ctx context.Context, userID, code string) error {
	if err := s.configured(); err != nil {
		return err
	}
	row, secret, err := s.loadSecret(ctx, userID)
	if err != nil {
		return err
	}
	if row == nil || row.Status != domain.MFAStatusEnabled {
		return apperr.New(apperr.CodeFailedPrecondition, "mfa is not enabled")
	}
	kind, ok := s.verifyAnyCode(ctx, userID, secret, code)
	if !ok {
		s.recordEvent(ctx, MFAuditEvent{UserID: userID, ActorID: userID, Action: "disable", Result: "failure"})
		return apperr.New(apperr.CodeUnauthenticated, "invalid verification code")
	}
	if err := s.mfa.DeleteByUserID(ctx, userID); err != nil {
		return apperr.Wrap(err, apperr.CodeInternal, "disable mfa failed")
	}
	if err := s.mfa.DeleteBackupCodes(ctx, userID); err != nil {
		return apperr.Wrap(err, apperr.CodeInternal, "clear backup codes failed")
	}
	s.recordEvent(ctx, MFAuditEvent{UserID: userID, ActorID: userID, Action: "disable", Result: "success", CodeKind: kind})
	return nil
}

// RegenerateBackupCodes 验 TOTP 后作废旧码、签发新一批（明文仅此一次返回）。
func (s *MFAService) RegenerateBackupCodes(ctx context.Context, userID, code string) ([]string, error) {
	if err := s.configured(); err != nil {
		return nil, err
	}
	row, secret, err := s.loadSecret(ctx, userID)
	if err != nil {
		return nil, err
	}
	if row == nil || row.Status != domain.MFAStatusEnabled {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "mfa is not enabled")
	}
	if !totp.Verify(secret, strings.TrimSpace(code), s.now().Unix()) {
		s.recordEvent(ctx, MFAuditEvent{UserID: userID, ActorID: userID, Action: "regenerate", Result: "failure", CodeKind: "totp"})
		return nil, apperr.New(apperr.CodeUnauthenticated, "invalid verification code")
	}
	codes, hashes, err := generateBackupCodePair()
	if err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "generate backup codes failed")
	}
	if err := s.mfa.ReplaceBackupCodes(ctx, userID, hashes); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInternal, "persist backup codes failed")
	}
	s.recordEvent(ctx, MFAuditEvent{UserID: userID, ActorID: userID, Action: "regenerate", Result: "success", CodeKind: "totp"})
	return codes, nil
}

// AdminReset 管理员重置目标用户 MFA（契约 §10.6）：清空秘密行+全部备份码；
// 不能重置自己（防误锁）；权限在路由层校验，此处只做领域语义与强审计。
func (s *MFAService) AdminReset(ctx context.Context, actorID, targetUserID string) error {
	if err := s.configured(); err != nil {
		return err
	}
	if strings.TrimSpace(targetUserID) == "" {
		return apperr.New(apperr.CodeInvalidArgument, "target user_id is required")
	}
	if actorID == targetUserID {
		return apperr.New(apperr.CodeInvalidArgument, "cannot reset own mfa; use disable flow")
	}
	if err := s.mfa.DeleteByUserID(ctx, targetUserID); err != nil {
		return apperr.Wrap(err, apperr.CodeInternal, "reset mfa failed")
	}
	if err := s.mfa.DeleteBackupCodes(ctx, targetUserID); err != nil {
		return apperr.Wrap(err, apperr.CodeInternal, "clear backup codes failed")
	}
	s.recordEvent(ctx, MFAuditEvent{UserID: targetUserID, ActorID: actorID, Action: "reset", Result: "success"})
	return nil
}

// VerifyLoginCode 登录二次校验（契约 §10.3）：TOTP 或备份码，备份码一次性消费。
// 供 AuthService 完成 mfa_token 换 TokenPair；失败统一 false 不区分原因。
func (s *MFAService) VerifyLoginCode(ctx context.Context, userID, code string) (string, bool) {
	if s == nil || s.mfa == nil || s.cipher == nil {
		return "", false
	}
	row, secret, err := s.loadSecret(ctx, userID)
	if err != nil || row == nil || row.Status != domain.MFAStatusEnabled {
		return "", false
	}
	return s.verifyAnyCode(ctx, userID, secret, code)
}

// MFAEnabled 判断用户是否已启用 MFA（登录链路门槛判定）。
func (s *MFAService) MFAEnabled(ctx context.Context, userID string) bool {
	if s == nil || s.mfa == nil {
		return false
	}
	row, err := s.mfa.GetByUserID(ctx, userID)
	if err != nil || row == nil {
		return false
	}
	return row.Status == domain.MFAStatusEnabled
}

// verifyAnyCode 先试 TOTP 再试备份码；备份码命中即消费。返回码型与是否通过。
func (s *MFAService) verifyAnyCode(ctx context.Context, userID, secret, code string) (string, bool) {
	code = strings.TrimSpace(code)
	if code == "" {
		return "", false
	}
	if totp.IsBackupCodeFormat(code) && !isSixDigits(code) {
		normalized := totp.NormalizeBackupCode(code)
		consumed, err := s.mfa.ConsumeBackupCode(ctx, userID, totp.HashBackupCode(normalized), s.now())
		if err == nil && consumed {
			return "backup", true
		}
		return "backup", false
	}
	if totp.Verify(secret, code, s.now().Unix()) {
		return "totp", true
	}
	return "totp", false
}

func isSixDigits(code string) bool {
	if len(code) != 6 {
		return false
	}
	for _, ch := range code {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func (s *MFAService) loadSecret(ctx context.Context, userID string) (*domain.UserMFA, string, error) {
	row, err := s.mfa.GetByUserID(ctx, userID)
	if err != nil {
		return nil, "", apperr.Wrap(err, apperr.CodeInternal, "load mfa state failed")
	}
	if row == nil {
		return nil, "", nil
	}
	secret, err := s.cipher.DecryptString(row.TOTPSecretEncrypted)
	if err != nil {
		return nil, "", apperr.Wrap(err, apperr.CodeInternal, "decrypt totp secret failed")
	}
	return row, secret, nil
}

func (s *MFAService) recordEvent(ctx context.Context, event MFAuditEvent) {
	if s.audit != nil {
		_ = s.audit.RecordMFAEvent(ctx, event)
	}
}

func generateBackupCodePair() (codes []string, hashes []string, err error) {
	codes, err = totp.GenerateBackupCodes(10)
	if err != nil {
		return nil, nil, err
	}
	hashes = make([]string, 0, len(codes))
	for _, code := range codes {
		hashes = append(hashes, totp.HashBackupCode(code))
	}
	return codes, hashes, nil
}
