package middleware

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"

	apperr "github.com/734965549/aiops/pkg/errors"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
)

// 认证相关 cookie 与 CSRF 头名称（契约见 ops/auth-contract.md）。
const (
	// AccessCookieName 存放 access token 的 httpOnly cookie。
	AccessCookieName = "aiops_access"
	// RefreshCookieName 存放 refresh token 的 httpOnly cookie（Path 限定 /api/identity）。
	RefreshCookieName = "aiops_refresh"
	// CSRFCookieName 存放 CSRF 令牌的非 httpOnly cookie，前端 JS 读取后回显到请求头。
	CSRFCookieName = "aiops_csrf"
	// CSRFHeaderName 前端回显 CSRF 令牌的请求头。
	CSRFHeaderName = "X-CSRF-Token"
)

// csrfAuthPaths 是建立或销毁认证 cookie 的公共端点（登录/刷新/登出/OAuth 回调），
// 即使请求尚未携带认证 cookie 也必须通过双提交校验，以抵御登录 CSRF。
var csrfAuthPaths = []string{
	"/api/identity/login",
	"/api/identity/login/external",
	"/api/identity/refresh",
	"/api/identity/logout",
}

const csrfOAuthPrefix = "/api/identity/oauth/"

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

func hasAuthCookies(c *gin.Context) bool {
	if v, err := c.Cookie(AccessCookieName); err == nil && v != "" {
		return true
	}
	if v, err := c.Cookie(RefreshCookieName); err == nil && v != "" {
		return true
	}
	return false
}

func isAuthCookieEndpoint(path string) bool {
	for _, p := range csrfAuthPaths {
		if path == p {
			return true
		}
	}
	return strings.HasPrefix(path, csrfOAuthPrefix)
}

func newCSRFToken() string {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	return hex.EncodeToString(buf)
}

// CSRFProtection 双提交校验中间件：
//   - 所有响应确保 aiops_csrf cookie 存在（非 httpOnly，SameSite=Lax），缺失时在响应前补发；
//   - 变更方法（POST/PUT/PATCH/DELETE）且请求携带认证 cookie、或命中认证端点时，
//     要求 X-CSRF-Token 头与 aiops_csrf cookie 值一致（常量时间比较），否则 403 CSRF_MISMATCH，
//     失败响应同样补发新 cookie，客户端读取后重试一次即可自愈；
//   - 仅使用 Bearer 头的 API 客户端（脚本/Agent/Webhook）不携带 cookie，直接放行——
//     浏览器无法跨站伪造 Authorization 头，不存在 CSRF 面。
//
// secure 控制 cookie 的 Secure 属性；domain 为空时不设置 Domain（仅当前主机）。
func CSRFProtection(secure bool, domain string) gin.HandlerFunc {
	return func(c *gin.Context) {
		cookieToken := ""
		if v, err := c.Cookie(CSRFCookieName); err == nil {
			cookieToken = v
		}

		protected := isMutatingMethod(c.Request.Method) && (hasAuthCookies(c) || isAuthCookieEndpoint(c.Request.URL.Path))
		if protected {
			headerToken := c.GetHeader(CSRFHeaderName)
			if cookieToken == "" || headerToken == "" ||
				subtle.ConstantTimeCompare([]byte(cookieToken), []byte(headerToken)) != 1 {
				// 失败响应也补发新令牌，前端读取 cookie 后自动重试一次即可恢复。
				ensureCSRFCookie(c, secure, domain, "")
				httpx.FailWith(c, apperr.CodeCSRFMismatch, "csrf token mismatch")
				c.Abort()
				return
			}
		}

		if cookieToken == "" {
			ensureCSRFCookie(c, secure, domain, "")
		}
		c.Next()
	}
}

// ensureCSRFCookie 在给定值缺失时生成新令牌并写入 cookie。
func ensureCSRFCookie(c *gin.Context, secure bool, domain, token string) string {
	if token == "" {
		token = newCSRFToken()
	}
	if token == "" {
		return ""
	}
	// maxAge 30 天：令牌只作双提交校验，随每次响应续期，无安全敏感语义。
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     CSRFCookieName,
		Value:    token,
		Path:     "/",
		Domain:   domain,
		MaxAge:   30 * 24 * 3600,
		Secure:   secure,
		HttpOnly: false,
		SameSite: http.SameSiteLaxMode,
	})
	return token
}
