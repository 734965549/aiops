package application

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // 测试镜像 RFC 6238 算法
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/identity/domain"
	"github.com/734965549/aiops/pkg/auth"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// ---- fakes ----

type fakeMFARepo struct {
	mu     sync.Mutex
	rows   map[string]*domain.UserMFA
	codes  map[string][]string // user -> unused hashes
	used   map[string]map[string]bool
}

func newFakeMFARepo() *fakeMFARepo {
	return &fakeMFARepo{rows: map[string]*domain.UserMFA{}, codes: map[string][]string{}, used: map[string]map[string]bool{}}
}

func (f *fakeMFARepo) GetByUserID(_ context.Context, userID string) (*domain.UserMFA, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row := f.rows[userID]
	if row == nil {
		return nil, nil
	}
	copy := *row
	return &copy, nil
}

func (f *fakeMFARepo) UpsertPending(_ context.Context, mfa *domain.UserMFA) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows[mfa.UserID] = &domain.UserMFA{
		UserID: mfa.UserID, Status: domain.MFAStatusPending,
		TOTPSecretEncrypted: append([]byte(nil), mfa.TOTPSecretEncrypted...),
	}
	return nil
}

func (f *fakeMFARepo) MarkEnabled(_ context.Context, userID string, enabledAt time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	row := f.rows[userID]
	if row == nil || row.Status != domain.MFAStatusPending {
		return errors.New("mfa enrollment not pending")
	}
	row.Status = domain.MFAStatusEnabled
	row.EnabledAt = &enabledAt
	return nil
}

func (f *fakeMFARepo) DeleteByUserID(_ context.Context, userID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.rows, userID)
	return nil
}

func (f *fakeMFARepo) ReplaceBackupCodes(_ context.Context, userID string, hashes []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.codes[userID] = append([]string(nil), hashes...)
	f.used[userID] = map[string]bool{}
	return nil
}

func (f *fakeMFARepo) ConsumeBackupCode(_ context.Context, userID, codeHash string, _ time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, hash := range f.codes[userID] {
		if hash == codeHash && !f.used[userID][hash] {
			f.used[userID][hash] = true
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeMFARepo) CountUnusedBackupCodes(_ context.Context, userID string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, hash := range f.codes[userID] {
		if !f.used[userID][hash] {
			count++
		}
	}
	return count, nil
}

func (f *fakeMFARepo) DeleteBackupCodes(_ context.Context, userID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.codes, userID)
	delete(f.used, userID)
	return nil
}

// testMFACipher AES-GCM 测试实现（与装配语义同形，key 固定）。
type testMFACipher struct{ key []byte }

func newTestMFACipher() testMFACipher {
	return testMFACipher{key: []byte("0123456789abcdef0123456789abcdef")}
}

func (c testMFACipher) EncryptString(plaintext string) ([]byte, error) {
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, []byte(plaintext), nil), nil
}

func (c testMFACipher) DecryptString(ciphertext []byte) (string, error) {
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(ciphertext) < gcm.NonceSize() {
		return "", errors.New("ciphertext too short")
	}
	plain, err := gcm.Open(nil, ciphertext[:gcm.NonceSize()], ciphertext[gcm.NonceSize():], nil)
	return string(plain), err
}

type fakeMFAAudit struct {
	mu     sync.Mutex
	events []MFAuditEvent
}

func (f *fakeMFAAudit) RecordMFAEvent(_ context.Context, event MFAuditEvent) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, event)
	return nil
}

func newTestMFAService() (*MFAService, *fakeMFARepo, *fakeMFAAudit) {
	repo := newFakeMFARepo()
	audit := &fakeMFAAudit{}
	return NewMFAService(repo, newTestMFACipher(), audit), repo, audit
}

// enrollAndConfirm 完成 enrollment 并返回（secret, backupCodes）。
func enrollAndConfirm(t *testing.T, svc *MFAService, repo *fakeMFARepo, userID string) (string, []string) {
	t.Helper()
	out, err := svc.Enroll(context.Background(), userID, "alice", "aiops")
	if err != nil {
		t.Fatalf("enroll: %v", err)
	}
	// 用秘密自算当前 TOTP 完成 confirm。
	row, _ := repo.GetByUserID(context.Background(), userID)
	if row == nil {
		t.Fatal("pending row missing")
	}
	code := totpCodeAt(t, out.SecretBase32, time.Now().Unix())
	codes, err := svc.Confirm(context.Background(), userID, code)
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	return out.SecretBase32, codes
}

func totpCodeAt(t *testing.T, secret string, unix int64) string {
	t.Helper()
	return testHOTP(t, secret, unix/30)
}

func testHOTP(t *testing.T, secretBase32 string, counter int64) string {
	t.Helper()
	// 测试内独立实现 HOTP（SHA1/6位）——与产品实现相互独立，互为校验。
	secret, err := decodeBase32NoPad(secretBase32)
	if err != nil {
		t.Fatalf("decode secret: %v", err)
	}
	return hotpSHA1(secret, counter)
}

func decodeBase32NoPad(in string) ([]byte, error) {
	return base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(in))
}

func hotpSHA1(secret []byte, counter int64) string {
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, uint64(counter))
	mac := hmac.New(sha1.New, secret)
	mac.Write(buf)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (uint32(sum[offset])&0x7f)<<24 |
		uint32(sum[offset+1])<<16 |
		uint32(sum[offset+2])<<8 |
		uint32(sum[offset+3])
	return fmt.Sprintf("%06d", value%1000000)
}

// ---- 测试 ----

func TestMFAServiceEnrollConfirmStatusFlow(t *testing.T) {
	svc, repo, audit := newTestMFAService()
	out, err := svc.Enroll(context.Background(), "user-1", "alice", "aiops")
	if err != nil {
		t.Fatalf("enroll: %v", err)
	}
	if len(out.SecretBase32) != 32 || !strings.Contains(out.OtpauthURL, out.SecretBase32) {
		t.Fatalf("enroll material invalid: %+v", out)
	}
	// pending 不启用。
	status, _ := svc.GetStatus(context.Background(), "user-1")
	if status.Enabled {
		t.Fatal("pending must not be enabled")
	}
	code := totpCodeAt(t, out.SecretBase32, time.Now().Unix())
	codes, err := svc.Confirm(context.Background(), "user-1", code)
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if len(codes) != 10 {
		t.Fatalf("backup codes count: %d", len(codes))
	}
	status, _ = svc.GetStatus(context.Background(), "user-1")
	if !status.Enabled || status.BackupCodesRemaining != 10 {
		t.Fatalf("status after confirm: %+v", status)
	}
	row, _ := repo.GetByUserID(context.Background(), "user-1")
	if row.Status != domain.MFAStatusEnabled {
		t.Fatalf("repo status: %v", row.Status)
	}
	// 审计链完整。
	actions := map[string]int{}
	for _, event := range audit.events {
		actions[event.Action+"/"+event.Result]++
	}
	if actions["enroll/success"] != 1 || actions["confirm/success"] != 1 {
		t.Fatalf("audit events missing: %+v", audit.events)
	}
}

func TestMFAServiceEnrollSecretNeverPlaintextInRepo(t *testing.T) {
	svc, repo, _ := newTestMFAService()
	out, _ := svc.Enroll(context.Background(), "user-1", "alice", "aiops")
	row, _ := repo.GetByUserID(context.Background(), "user-1")
	if strings.Contains(string(row.TOTPSecretEncrypted), out.SecretBase32) {
		t.Fatal("secret must be encrypted at rest")
	}
}

func TestMFAServiceConfirmWrongCodeRejected(t *testing.T) {
	svc, _, _ := newTestMFAService()
	_, err := svc.Enroll(context.Background(), "user-1", "alice", "aiops")
	if err != nil {
		t.Fatalf("enroll: %v", err)
	}
	_, err = svc.Confirm(context.Background(), "user-1", "000000")
	var app *apperr.Error
	if !errors.As(err, &app) || app.Code != apperr.CodeUnauthenticated {
		t.Fatalf("wrong code must be unauthenticated: %v", err)
	}
	// 失败不启用。
	status, _ := svc.GetStatus(context.Background(), "user-1")
	if status.Enabled {
		t.Fatal("failed confirm must not enable")
	}
}

func TestMFAServiceDisableRequiresValidCode(t *testing.T) {
	repo := newFakeMFARepo()
	svc := NewMFAService(repo, newTestMFACipher(), nil)
	secret, _ := enrollAndConfirm(t, svc, repo, "user-1")
	// 错误码拒绝。
	if err := svc.Disable(context.Background(), "user-1", "000000"); err == nil {
		t.Fatal("wrong code must reject disable")
	}
	// 正确 TOTP 通过。
	code := totpCodeAt(t, secret, time.Now().Unix())
	if err := svc.Disable(context.Background(), "user-1", code); err != nil {
		t.Fatalf("disable with valid totp: %v", err)
	}
	status, _ := svc.GetStatus(context.Background(), "user-1")
	if status.Enabled {
		t.Fatal("mfa must be disabled")
	}
	// 备份码同步清空。
	remaining, _ := repo.CountUnusedBackupCodes(context.Background(), "user-1")
	if remaining != 0 {
		t.Fatalf("backup codes must be cleared: %d", remaining)
	}
}

func TestMFAServiceBackupCodeLoginSingleUse(t *testing.T) {
	repo := newFakeMFARepo()
	audit := &fakeMFAAudit{}
	svc := NewMFAService(repo, newTestMFACipher(), audit)
	_, codes := enrollAndConfirm(t, svc, repo, "user-1")
	code := codes[0]
	kind, ok := svc.VerifyLoginCode(context.Background(), "user-1", code)
	if !ok || kind != "backup" {
		t.Fatalf("backup code must verify: kind=%s ok=%v", kind, ok)
	}
	// 一次性：重放拒绝。
	if _, ok := svc.VerifyLoginCode(context.Background(), "user-1", code); ok {
		t.Fatal("backup code replay must be rejected")
	}
	status, _ := svc.GetStatus(context.Background(), "user-1")
	if status.BackupCodesRemaining != 9 {
		t.Fatalf("remaining: %d", status.BackupCodesRemaining)
	}
}

func TestMFAServiceTOTPLoginVerify(t *testing.T) {
	repo := newFakeMFARepo()
	svc := NewMFAService(repo, newTestMFACipher(), nil)
	secret, _ := enrollAndConfirm(t, svc, repo, "user-1")
	kind, ok := svc.VerifyLoginCode(context.Background(), "user-1", totpCodeAt(t, secret, time.Now().Unix()))
	if !ok || kind != "totp" {
		t.Fatalf("totp must verify: kind=%s ok=%v", kind, ok)
	}
}

func TestMFAServiceRegenerateInvalidatesOldCodes(t *testing.T) {
	repo := newFakeMFARepo()
	svc := NewMFAService(repo, newTestMFACipher(), nil)
	secret, codes := enrollAndConfirm(t, svc, repo, "user-1")
	newCodes, err := svc.RegenerateBackupCodes(context.Background(), "user-1", totpCodeAt(t, secret, time.Now().Unix()))
	if err != nil {
		t.Fatalf("regenerate: %v", err)
	}
	if len(newCodes) != 10 {
		t.Fatalf("new codes count: %d", len(newCodes))
	}
	if _, ok := svc.VerifyLoginCode(context.Background(), "user-1", codes[0]); ok {
		t.Fatal("old backup code must be invalidated")
	}
	if _, ok := svc.VerifyLoginCode(context.Background(), "user-1", newCodes[0]); !ok {
		t.Fatal("new backup code must verify")
	}
}

func TestMFAServiceAdminReset(t *testing.T) {
	repo := newFakeMFARepo()
	audit := &fakeMFAAudit{}
	svc := NewMFAService(repo, newTestMFACipher(), audit)
	enrollAndConfirm(t, svc, repo, "user-1")
	// 自我重置拒绝。
	if err := svc.AdminReset(context.Background(), "user-1", "user-1"); err == nil {
		t.Fatal("self reset must be rejected")
	}
	// 管理员重置成功。
	if err := svc.AdminReset(context.Background(), "admin-1", "user-1"); err != nil {
		t.Fatalf("admin reset: %v", err)
	}
	status, _ := svc.GetStatus(context.Background(), "user-1")
	if status.Enabled {
		t.Fatal("reset must clear mfa")
	}
	found := false
	for _, event := range audit.events {
		if event.Action == "reset" && event.ActorID == "admin-1" && event.UserID == "user-1" {
			found = true
		}
	}
	if !found {
		t.Fatal("reset audit must record actor and target")
	}
}

func TestMFAServiceEnrollWhileEnabledRejected(t *testing.T) {
	repo := newFakeMFARepo()
	svc := NewMFAService(repo, newTestMFACipher(), nil)
	enrollAndConfirm(t, svc, repo, "user-1")
	_, err := svc.Enroll(context.Background(), "user-1", "alice", "aiops")
	var app *apperr.Error
	if !errors.As(err, &app) || app.Code != apperr.CodeFailedPrecondition {
		t.Fatalf("re-enroll while enabled must be failed-precondition: %v", err)
	}
}

// ---- AuthService 登录链路 MFA 门槛 ----

func TestAuthServiceLoginMFAChallengeFlow(t *testing.T) {
	svc, repo := newTestAuthService(t, auth.NoopRefreshTokenStore{})
	mfaRepo := newFakeMFARepo()
	mfaSvc := NewMFAService(mfaRepo, newTestMFACipher(), nil)
	svc.SetMFAService(mfaSvc)

	// 未启用 MFA——直接签发 TokenPair。
	outcome, err := svc.Login(context.Background(), LoginInput{Username: "alice", Password: "secret123"})
	if err != nil || outcome == nil || outcome.MFARequired || outcome.Tokens == nil {
		t.Fatalf("non-mfa login must issue tokens: %+v err=%v", outcome, err)
	}

	// 启用 MFA。
	secret, backupCodes := enrollAndConfirm(t, mfaSvc, mfaRepo, "user-1")

	// 登录只拿挑战，不拿 token。
	outcome, err = svc.Login(context.Background(), LoginInput{Username: "alice", Password: "secret123"})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if !outcome.MFARequired || outcome.MFAToken == "" || outcome.Tokens != nil {
		t.Fatalf("mfa user must get challenge only: %+v", outcome)
	}
	// mfa token 不是 access token——中间件 typ 校验拒绝。
	if _, err := svc.jwt.Verify(outcome.MFAToken, auth.TokenTypeAccess); err == nil {
		t.Fatal("mfa token must not verify as access")
	}

	// 错误码——统一 UNAUTHENTICATED。
	_, err = svc.CompleteMFALogin(context.Background(), outcome.MFAToken, "000000")
	var app *apperr.Error
	if !errors.As(err, &app) || app.Code != apperr.CodeUnauthenticated {
		t.Fatalf("wrong code: %v", err)
	}
	// 正确 TOTP——签发正式 TokenPair。
	pair, err := svc.CompleteMFALogin(context.Background(), outcome.MFAToken, totpCodeAt(t, secret, time.Now().Unix()))
	if err != nil || pair == nil || pair.AccessToken == "" {
		t.Fatalf("complete login: pair=%+v err=%v", pair, err)
	}
	// 备份码路径同样可登录且一次性。
	outcome, _ = svc.Login(context.Background(), LoginInput{Username: "alice", Password: "secret123"})
	pair, err = svc.CompleteMFALogin(context.Background(), outcome.MFAToken, backupCodes[0])
	if err != nil || pair == nil {
		t.Fatalf("backup code login: %v", err)
	}
	outcome, _ = svc.Login(context.Background(), LoginInput{Username: "alice", Password: "secret123"})
	if _, err := svc.CompleteMFALogin(context.Background(), outcome.MFAToken, backupCodes[0]); err == nil {
		t.Fatal("backup code replay must fail")
	}
	_ = repo
}

func TestAuthServiceCompleteMFARejectsInvalidToken(t *testing.T) {
	svc, _ := newTestAuthService(t, auth.NoopRefreshTokenStore{})
	svc.SetMFAService(NewMFAService(newFakeMFARepo(), newTestMFACipher(), nil))
	_, err := svc.CompleteMFALogin(context.Background(), "garbage-token", "123456")
	var app *apperr.Error
	if !errors.As(err, &app) || app.Code != apperr.CodeUnauthenticated {
		t.Fatalf("invalid mfa token: %v", err)
	}
	// access token 不能冒充 mfa token。
	svcNoMFA, _ := newTestAuthService(t, auth.NoopRefreshTokenStore{})
	outcome, err := svcNoMFA.Login(context.Background(), LoginInput{Username: "alice", Password: "secret123"})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	_, err = svc.CompleteMFALogin(context.Background(), outcome.Tokens.AccessToken, "123456")
	if !errors.As(err, &app) || app.Code != apperr.CodeUnauthenticated {
		t.Fatalf("access token must not pass mfa verify: %v", err)
	}
}
