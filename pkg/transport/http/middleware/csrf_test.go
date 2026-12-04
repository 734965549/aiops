package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func newCSRFTestEngine() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(CSRFProtection(false, ""))
	r.POST("/api/identity/login", func(c *gin.Context) { c.JSON(200, gin.H{"ok": true}) })
	r.POST("/api/data", func(c *gin.Context) { c.JSON(200, gin.H{"ok": true}) })
	r.GET("/api/data", func(c *gin.Context) { c.JSON(200, gin.H{"ok": true}) })
	return r
}

func csrfCookies(req *http.Request, token string) {
	req.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: token})
}

func TestCSRFLoginWithoutTokenRejected(t *testing.T) {
	r := newCSRFTestEngine()
	req := httptest.NewRequest(http.MethodPost, "/api/identity/login", strings.NewReader("{}"))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "CSRF_MISMATCH") {
		t.Fatalf("expected CSRF_MISMATCH, body=%s", w.Body.String())
	}
	// 失败响应应补发 csrf cookie（自愈路径）。
	found := false
	for _, ck := range w.Result().Cookies() {
		if ck.Name == CSRFCookieName && ck.Value != "" {
			found = true
		}
	}
	if !found {
		t.Fatal("expected csrf cookie in failure response")
	}
}

func TestCSRFLoginWithMatchingTokenPasses(t *testing.T) {
	r := newCSRFTestEngine()
	req := httptest.NewRequest(http.MethodPost, "/api/identity/login", strings.NewReader("{}"))
	csrfCookies(req, "tok-1")
	req.Header.Set(CSRFHeaderName, "tok-1")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestCSRFLoginWithMismatchedTokenRejected(t *testing.T) {
	r := newCSRFTestEngine()
	req := httptest.NewRequest(http.MethodPost, "/api/identity/login", strings.NewReader("{}"))
	csrfCookies(req, "tok-1")
	req.Header.Set(CSRFHeaderName, "tok-evil")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestCSRFBearerOnlyRequestPasses(t *testing.T) {
	// 无 cookie 的 Bearer API 客户端不受 CSRF 约束（浏览器无法伪造 Authorization 头）。
	r := newCSRFTestEngine()
	req := httptest.NewRequest(http.MethodPost, "/api/data", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer abc")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestCSRFRequiredWhenAuthCookiePresent(t *testing.T) {
	// 携带认证 cookie 的变更请求必须过双提交校验，即使不是认证端点。
	r := newCSRFTestEngine()
	req := httptest.NewRequest(http.MethodPost, "/api/data", strings.NewReader("{}"))
	req.AddCookie(&http.Cookie{Name: AccessCookieName, Value: "access"})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/data", strings.NewReader("{}"))
	req2.AddCookie(&http.Cookie{Name: AccessCookieName, Value: "access"})
	csrfCookies(req2, "tok-2")
	req2.Header.Set(CSRFHeaderName, "tok-2")
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w2.Code, w2.Body.String())
	}
}

func TestCSRFSafeMethodIssuesCookie(t *testing.T) {
	r := newCSRFTestEngine()
	req := httptest.NewRequest(http.MethodGet, "/api/data", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	found := false
	for _, ck := range w.Result().Cookies() {
		if ck.Name == CSRFCookieName && ck.Value != "" {
			found = true
			if ck.HttpOnly {
				t.Fatal("csrf cookie must not be httpOnly")
			}
		}
	}
	if !found {
		t.Fatal("GET response should issue csrf cookie")
	}
}

func TestExtractAccessTokenFallsBackToCookie(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: AccessCookieName, Value: "cookie-token"})
	c.Request = req
	if got := extractAccessToken(c); got != "cookie-token" {
		t.Fatalf("cookie fallback got=%q", got)
	}

	// Bearer 优先于 cookie。
	req.Header.Set("Authorization", "Bearer header-token")
	if got := extractAccessToken(c); got != "header-token" {
		t.Fatalf("bearer priority got=%q", got)
	}
}
