package http

import (
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // 测试镜像 RFC 6238 算法生成有效动态码
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	identityapp "github.com/734965549/aiops/internal/identity/application"
	"github.com/734965549/aiops/internal/identity/domain"
	"github.com/734965549/aiops/internal/server"
	"github.com/734965549/aiops/pkg/auth"
	"github.com/734965549/aiops/pkg/config"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/gin-gonic/gin"
)

// handler_mfa_test.go 登录 MFA 挑战/二次校验端点级钉值（批次 F6d）——
// 应用层语义由 mfa_service_test 覆盖；此处钉 HTTP 装配层契约：
// 挑战响应形状（前端分支依据）、正式 token/cookie 不提前发放、/login/mfa 限流接线。

// ---- 精简 in-memory fakes（仅登录链路用到的行为；单测串行无需锁）----

type fakeMFAStore struct {
	row *domain.UserMFA
}

func (f *fakeMFAStore) GetByUserID(_ context.Context, userID string) (*domain.UserMFA, error) {
	if f.row == nil || f.row.UserID != userID {
		return nil, nil
	}
	copy := *f.row
	return &copy, nil
}

func (f *fakeMFAStore) UpsertPending(context.Context, *domain.UserMFA) error {
	return errors.New("not implemented in login-flow fake")
}

func (f *fakeMFAStore) MarkEnabled(context.Context, string, time.Time) error {
	return errors.New("not implemented in login-flow fake")
}

func (f *fakeMFAStore) DeleteByUserID(context.Context, string) error {
	return errors.New("not implemented in login-flow fake")
}

func (f *fakeMFAStore) ReplaceBackupCodes(context.Context, string, []string) error {
	return errors.New("not implemented in login-flow fake")
}

func (f *fakeMFAStore) ConsumeBackupCode(context.Context, string, string, time.Time) (bool, error) {
	return false, nil
}

func (f *fakeMFAStore) CountUnusedBackupCodes(context.Context, string) (int, error) {
	return 0, nil
}

func (f *fakeMFAStore) DeleteBackupCodes(context.Context, string) error {
	return errors.New("not implemented in login-flow fake")
}

// passthroughCipher 测试加解密端口：base32 往返（语义只需可逆，机密性由装配层 vault 承担）。
type passthroughCipher struct{}

func (passthroughCipher) EncryptString(plaintext string) ([]byte, error) {
	return []byte("enc:" + plaintext), nil
}

func (passthroughCipher) DecryptString(ciphertext []byte) (string, error) {
	return strings.TrimPrefix(string(ciphertext), "enc:"), nil
}

type denyAllLimiter struct{}

func (denyAllLimiter) Allow(context.Context, string, string) error {
	// 镜像真实限流器错误形态（pkg/auth/login_limiter.go）：ResourceExhausted → 429。
	return apperr.New(apperr.CodeResourceExhausted, "too many login attempts from this IP")
}

func (denyAllLimiter) RecordFailure(context.Context, string, string) error { return nil }
func (denyAllLimiter) RecordSuccess(context.Context, string, string) error { return nil }

// testTOTPCode 镜像 RFC 6238 生成当前窗口动态码（与应用层测试同形）。
func testTOTPCode(t *testing.T, secretBase32 string, unix int64) string {
	t.Helper()
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(secretBase32))
	if err != nil {
		t.Fatalf("decode secret: %v", err)
	}
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, uint64(unix/30))
	mac := hmac.New(sha1.New, secret)
	mac.Write(buf)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	code := (uint32(sum[offset])&0x7f)<<24 | uint32(sum[offset+1])<<16 | uint32(sum[offset+2])<<8 | uint32(sum[offset+3])
	return fmt.Sprintf("%06d", code%1000000)
}

const testMFASecret = "JBSWY3DPEHPK3PXP"

func newMFATestEngine(t *testing.T, limiter auth.LoginAttemptLimiter, audit AuthAuditService) *gin.Engine {
	t.Helper()
	hash, err := auth.HashPassword("secret123")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	repo := newFakeAuthUserRepo(&domain.User{
		ID: "user-1", Username: "alice", PasswordHash: hash, Status: domain.UserStatusActive,
	})
	jwtMgr, err := auth.NewJWTManager(auth.Options{
		Secret:     "http-auth-test-secret-with-length",
		Issuer:     "aiops-test",
		AccessTTL:  time.Hour,
		RefreshTTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("jwt manager: %v", err)
	}
	authSvc := identityapp.NewAuthService(repo, jwtMgr, auth.NoopRefreshTokenStore{}, nil, nil, nil, nil, nil, "")
	enabledAt := time.Now().Add(-time.Hour)
	mfaSvc := identityapp.NewMFAService(&fakeMFAStore{row: &domain.UserMFA{
		UserID:              "user-1",
		Status:              domain.MFAStatusEnabled,
		TOTPSecretEncrypted: []byte("enc:" + testMFASecret),
		EnabledAt:           &enabledAt,
	}}, passthroughCipher{}, nil)
	authSvc.SetMFAService(mfaSvc)
	userSvc := identityapp.NewUserService(repo)
	if limiter == nil {
		limiter = auth.NoopLoginAttemptLimiter{}
	}
	handler := NewHandler(userSvc, authSvc, nil, nil, limiter, audit, nil)

	return server.NewEngine(server.Options{
		Cfg: &config.Config{
			App:      config.AppConfig{Env: "dev", Timezone: "Asia/Shanghai"},
			Server:   config.ServerConfig{Port: 8080},
			Database: config.DatabaseConfig{Host: "127.0.0.1", Name: "aiops", SSLMode: "disable"},
			Auth:     config.AuthConfig{JWTSecret: config.DefaultJWTSecretPlaceholder},
		},
		Authenticator: auth.NewJWTAuthenticator(jwtMgr),
		Registrars:    []server.RouteRegistrar{NewRegistrar(handler, nil)},
		StartedAt:     time.Now(),
	})
}

func decodeDataMap(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode data map: %v", err)
	}
	return out
}

func postJSON(t *testing.T, engine *gin.Engine, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	withCSRF(req)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w
}

func TestHTTPLoginReturnsMFAChallengeShape(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := newMFATestEngine(t, nil, nil)

	w := postJSON(t, engine, "/api/identity/login", `{"username":"alice","password":"secret123"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("login status=%d body=%s", w.Code, w.Body.String())
	}
	resp := decodeAPIEnvelope(t, w.Body.Bytes())
	if resp.Code != "OK" {
		t.Fatalf("login code=%q body=%s", resp.Code, w.Body.String())
	}
	payload := decodeDataMap(t, resp.Data)
	if payload["mfa_required"] != true {
		t.Fatalf("expected mfa_required=true, got %v", payload["mfa_required"])
	}
	mfaToken, _ := payload["mfa_token"].(string)
	if mfaToken == "" {
		t.Fatal("expected non-empty mfa_token")
	}
	// 挑战阶段绝不提前发放正式 token 或认证 cookie（契约 §10.3）。
	if _, exists := payload["access_token"]; exists {
		t.Fatal("challenge response must not carry access_token")
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == "aiops_access" || c.Name == "aiops_refresh" {
			t.Fatalf("challenge response must not set auth cookie %s", c.Name)
		}
	}
}

func TestHTTPLoginMFACompleteFlow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := newMFATestEngine(t, nil, nil)

	w := postJSON(t, engine, "/api/identity/login", `{"username":"alice","password":"secret123"}`)
	resp := decodeAPIEnvelope(t, w.Body.Bytes())
	mfaToken := decodeDataMap(t, resp.Data)["mfa_token"].(string)

	// 错误动态码统一 401。
	badBody := fmt.Sprintf(`{"mfa_token":%q,"code":"000000"}`, mfaToken)
	badW := postJSON(t, engine, "/api/identity/login/mfa", badBody)
	if badW.Code != http.StatusUnauthorized {
		t.Fatalf("wrong code status=%d body=%s", badW.Code, badW.Body.String())
	}

	// 正确 TOTP 换发正式 TokenPair。
	code := testTOTPCode(t, testMFASecret, time.Now().Unix())
	okBody := fmt.Sprintf(`{"mfa_token":%q,"code":%q}`, mfaToken, code)
	okW := postJSON(t, engine, "/api/identity/login/mfa", okBody)
	if okW.Code != http.StatusOK {
		t.Fatalf("complete status=%d body=%s", okW.Code, okW.Body.String())
	}
	okResp := decodeAPIEnvelope(t, okW.Body.Bytes())
	tokens := decodeTokenPair(t, okResp.Data)
	if tokens.AccessToken == "" || tokens.RefreshToken == "" {
		t.Fatalf("missing tokens after mfa complete: %+v", tokens)
	}
}

func TestHTTPLoginMFARejectsGarbageToken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := newMFATestEngine(t, nil, nil)
	w := postJSON(t, engine, "/api/identity/login/mfa", `{"mfa_token":"garbage","code":"123456"}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("garbage token status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestHTTPLoginMFARateLimited(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := newMFATestEngine(t, denyAllLimiter{}, nil)
	w := postJSON(t, engine, "/api/identity/login/mfa", `{"mfa_token":"x","code":"123456"}`)
	// 限流拒绝必须在验签/校验之前生效——非 401 统一错误，而是限流自身错误面。
	if w.Code == http.StatusUnauthorized {
		t.Fatalf("rate limiter did not gate before verification: status=%d body=%s", w.Code, w.Body.String())
	}
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 from limiter, got status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestHTTPLoginMFAChallengeAuditedAsPendingNotFullSuccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	audits := &fakeAuthAuditService{}
	engine := newMFATestEngine(t, nil, audits)

	// 挑战阶段：login 事件 success 但 reason=mfa_required——不得记成无修饰的完整登录成功（验收 1.7.7）。
	w := postJSON(t, engine, "/api/identity/login", `{"username":"alice","password":"secret123"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("login status=%d", w.Code)
	}
	loginEvents := audits.eventsWithName(domain.AuthAuditEventLogin)
	if len(loginEvents) != 1 {
		t.Fatalf("expected exactly 1 login audit, got %d", len(loginEvents))
	}
	if loginEvents[0].Reason != "mfa_required" {
		t.Fatalf("challenge-stage login audit reason=%q, want mfa_required", loginEvents[0].Reason)
	}

	// 二次校验完成：独立 login_mfa 事件 success，与主身份验证事件区分。
	mfaToken := decodeDataMap(t, decodeAPIEnvelope(t, w.Body.Bytes()).Data)["mfa_token"].(string)
	code := testTOTPCode(t, testMFASecret, time.Now().Unix())
	okW := postJSON(t, engine, "/api/identity/login/mfa", fmt.Sprintf(`{"mfa_token":%q,"code":%q}`, mfaToken, code))
	if okW.Code != http.StatusOK {
		t.Fatalf("complete status=%d body=%s", okW.Code, okW.Body.String())
	}
	mfaEvents := audits.eventsWithName(domain.AuthAuditEventLoginMFA)
	if len(mfaEvents) != 1 {
		t.Fatalf("expected exactly 1 login_mfa audit, got %d", len(mfaEvents))
	}
	if mfaEvents[0].Result != domain.AuthAuditResultSuccess {
		t.Fatalf("login_mfa audit result=%q, want success", mfaEvents[0].Result)
	}
}
