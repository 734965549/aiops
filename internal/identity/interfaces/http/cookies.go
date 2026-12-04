package http

import (
	"net/http"
	"time"

	"github.com/734965549/aiops/internal/identity/application"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	"github.com/gin-gonic/gin"
)

// AuthCookieConfig 控制认证 cookie 的签发属性，由装配层从 config.AuthConfig 注入。
type AuthCookieConfig struct {
	Secure     bool
	Domain     string
	AccessTTL  time.Duration
	RefreshTTL time.Duration
}

// SetAuthCookieConfig 注入 cookie 签发配置；未注入时 AccessTTL/RefreshTTL 走保守默认值。
func (h *Handler) SetAuthCookieConfig(cfg AuthCookieConfig) {
	if h == nil {
		return
	}
	if cfg.AccessTTL <= 0 {
		cfg.AccessTTL = 2 * time.Hour
	}
	if cfg.RefreshTTL <= 0 {
		cfg.RefreshTTL = 7 * 24 * time.Hour
	}
	h.cookieCfg = cfg
}

// setAuthCookies 在登录/刷新成功后签发三个 cookie：
//   - aiops_access：httpOnly，Path=/，max-age 与 access token TTL 对齐；
//   - aiops_refresh：httpOnly，Path 限定 /api/identity，仅刷新/登出链路携带；
//   - aiops_csrf：非 httpOnly，供前端读取后回显 X-CSRF-Token（双提交校验）。
//
// token 对仍随 JSON 响应返回，供脚本与 API 客户端走 Bearer 通道（契约双通道设计）。
func (h *Handler) setAuthCookies(c *gin.Context, tokens *application.TokenPair) {
	if tokens == nil {
		return
	}
	cfg := h.cookieCfg
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     middleware.AccessCookieName,
		Value:    tokens.AccessToken,
		Path:     "/",
		Domain:   cfg.Domain,
		MaxAge:   int(cfg.AccessTTL.Seconds()),
		Secure:   cfg.Secure,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     middleware.RefreshCookieName,
		Value:    tokens.RefreshToken,
		Path:     "/api/identity",
		Domain:   cfg.Domain,
		MaxAge:   int(cfg.RefreshTTL.Seconds()),
		Secure:   cfg.Secure,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// clearAuthCookies 在登出时过期两个认证 cookie；CSRF cookie 由中间件按需续发，无需清理。
func (h *Handler) clearAuthCookies(c *gin.Context) {
	cfg := h.cookieCfg
	for _, item := range []struct {
		name string
		path string
	}{
		{middleware.AccessCookieName, "/"},
		{middleware.RefreshCookieName, "/api/identity"},
	} {
		http.SetCookie(c.Writer, &http.Cookie{
			Name:     item.name,
			Value:    "",
			Path:     item.path,
			Domain:   cfg.Domain,
			MaxAge:   -1,
			Secure:   cfg.Secure,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		})
	}
}

// refreshTokenFromRequest 解析 refresh token：优先 JSON body（脚本/API 客户端），
// 缺省时回退到 httpOnly cookie（浏览器前端登出/刷新不再接触 token 本体）。
func refreshTokenFromRequest(c *gin.Context, bodyToken string) string {
	if bodyToken != "" {
		return bodyToken
	}
	if v, err := c.Cookie(middleware.RefreshCookieName); err == nil {
		return v
	}
	return ""
}
