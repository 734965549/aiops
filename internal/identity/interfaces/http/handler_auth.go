package http

import (
	"strings"

	"github.com/734965549/aiops/internal/identity/application"
	"github.com/734965549/aiops/internal/identity/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
)

// handler_auth.go 认证会话端点（批次 F6d 拆分：handler.go 超 800 行硬顶后按职责切出）——
// 登录（本地/外部/OAuth）、MFA 二次校验、refresh、logout、身份源发现。
// 共享 helper（限流/审计/allowlist/cookie）留在 handler.go，同包直接调用。

// loginRequest 是 /api/identity/login 的入参。
type loginRequest struct {
	Username   string `json:"username" binding:"required"`
	Password   string `json:"password" binding:"required"`
	ProviderID string `json:"provider_id"`
}

// externalLoginRequest 是 /api/identity/login/external 的入参。
type externalLoginRequest struct {
	ProviderID string `json:"provider_id" binding:"required"`
	Username   string `json:"username" binding:"required"`
	Password   string `json:"password" binding:"required"`
}

// oauthCallbackRequest 是 OAuth 回调 JSON 入参（前端代理回调时使用）。
type oauthCallbackRequest struct {
	ProviderID string `json:"provider_id" binding:"required"`
	Code       string `json:"code" binding:"required"`
	State      string `json:"state"`
}

// Login 接收用户名密码，返回 access/refresh token 对。
func (h *Handler) Login(c *gin.Context) {
	if h.auth == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "authentication is not enabled")
		return
	}
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "username and password are required")
		return
	}
	ctx := c.Request.Context()
	if err := h.requireLoginIP(c); err != nil {
		h.recordAuthAudit(ctx, c, domain.AuthAudit{
			Username:   req.Username,
			ProviderID: req.ProviderID,
			Event:      domain.AuthAuditEventLogin,
			Method:     loginAuditMethod(req.ProviderID),
			Result:     domain.AuthAuditResultFailure,
			Reason:     authAuditReason(err),
		})
		httpx.Fail(c, err)
		return
	}
	if err := h.allowLoginAttempt(ctx, c.ClientIP(), req.Username); err != nil {
		h.recordAuthAudit(ctx, c, domain.AuthAudit{
			Username:   req.Username,
			ProviderID: req.ProviderID,
			Event:      domain.AuthAuditEventLogin,
			Method:     loginAuditMethod(req.ProviderID),
			Result:     domain.AuthAuditResultFailure,
			Reason:     authAuditReason(err),
		})
		httpx.Fail(c, err)
		return
	}
	var outcome *application.LoginOutcome
	var err error
	if strings.TrimSpace(req.ProviderID) != "" {
		outcome, err = h.auth.LoginExternal(ctx, application.ExternalLoginInput{
			ProviderID: req.ProviderID,
			Username:   req.Username,
			Password:   req.Password,
		})
	} else {
		outcome, err = h.auth.Login(ctx, application.LoginInput{
			Username: req.Username,
			Password: req.Password,
		})
	}
	if err != nil {
		if isAuthFailure(err) {
			_ = h.recordLoginFailure(ctx, c.ClientIP(), req.Username)
		}
		h.recordAuthAudit(ctx, c, domain.AuthAudit{
			Username:   req.Username,
			ProviderID: req.ProviderID,
			Event:      domain.AuthAuditEventLogin,
			Method:     loginAuditMethod(req.ProviderID),
			Result:     domain.AuthAuditResultFailure,
			Reason:     authAuditReason(err),
		})
		httpx.Fail(c, err)
		return
	}
	if outcome != nil && outcome.MFARequired {
		// 批次 F6d：主身份验证通过但已启用 MFA——不写 cookie、不发正式 token；
		// 密码验证成功仍计入限流成功桶（防爆破口径与旧行为一致）。
		_ = h.recordLoginSuccess(ctx, c.ClientIP(), req.Username)
		h.recordAuthAudit(ctx, c, domain.AuthAudit{
			Username:   req.Username,
			ProviderID: req.ProviderID,
			Event:      domain.AuthAuditEventLogin,
			Method:     loginAuditMethod(req.ProviderID),
			Result:     domain.AuthAuditResultSuccess,
			Reason:     "mfa_required",
		})
		httpx.OK(c, gin.H{"mfa_required": true, "mfa_token": outcome.MFAToken})
		return
	}
	tokens := outcome.Tokens
	_ = h.recordLoginSuccess(ctx, c.ClientIP(), req.Username)
	h.recordAuthAudit(ctx, c, domain.AuthAudit{
		UserID:     tokenUserID(tokens),
		Username:   tokenUsername(tokens, req.Username),
		ProviderID: req.ProviderID,
		Event:      domain.AuthAuditEventLogin,
		Method:     loginAuditMethod(req.ProviderID),
		Result:     domain.AuthAuditResultSuccess,
	})
	h.setAuthCookies(c, tokens)
	httpx.OK(c, tokens)
}

// LoginMFA 登录二次校验（契约 §10.3）：mfa_token + TOTP/备份码换正式 TokenPair。
func (h *Handler) LoginMFA(c *gin.Context) {
	if h.auth == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "authentication is not enabled")
		return
	}
	var req loginMFARequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "mfa_token and code are required")
		return
	}
	ctx := c.Request.Context()
	// 限流 keyed 仅按 IP（username=""）：验签前无法解析用户身份，契约 §10.3 如实登记该口径。
	// 防爆破依然有效——IP 窗口与失败锁定对 TOTP/备份码猜测面充足。
	if err := h.allowLoginAttempt(ctx, c.ClientIP(), ""); err != nil {
		h.recordAuthAudit(ctx, c, domain.AuthAudit{
			Event:  domain.AuthAuditEventLoginMFA,
			Method: domain.AuthAuditMethodLocal,
			Result: domain.AuthAuditResultFailure,
			Reason: authAuditReason(err),
		})
		httpx.Fail(c, err)
		return
	}
	tokens, err := h.auth.CompleteMFALogin(ctx, req.MFAToken, req.Code)
	if err != nil {
		_ = h.recordLoginFailure(ctx, c.ClientIP(), "")
		h.recordAuthAudit(ctx, c, domain.AuthAudit{
			Event:  domain.AuthAuditEventLoginMFA,
			Method: domain.AuthAuditMethodLocal,
			Result: domain.AuthAuditResultFailure,
			Reason: authAuditReason(err),
		})
		httpx.Fail(c, err)
		return
	}
	_ = h.recordLoginSuccess(ctx, c.ClientIP(), "")
	h.recordAuthAudit(ctx, c, domain.AuthAudit{
		UserID:   tokenUserID(tokens),
		Username: tokenUsername(tokens, ""),
		Event:    domain.AuthAuditEventLoginMFA,
		Method:   domain.AuthAuditMethodLocal,
		Result:   domain.AuthAuditResultSuccess,
	})
	h.setAuthCookies(c, tokens)
	httpx.OK(c, tokens)
}

type loginMFARequest struct {
	MFAToken string `json:"mfa_token" binding:"required"`
	Code     string `json:"code" binding:"required"`
}

// LoginExternal LDAP/AD 等企业身份源登录。
func (h *Handler) LoginExternal(c *gin.Context) {
	if h.auth == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "authentication is not enabled")
		return
	}
	var req externalLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "provider_id, username and password are required")
		return
	}
	ctx := c.Request.Context()
	if err := h.requireLoginIP(c); err != nil {
		h.recordAuthAudit(ctx, c, domain.AuthAudit{
			Username:   req.Username,
			ProviderID: req.ProviderID,
			Event:      domain.AuthAuditEventLogin,
			Method:     domain.AuthAuditMethodExternal,
			Result:     domain.AuthAuditResultFailure,
			Reason:     authAuditReason(err),
		})
		httpx.Fail(c, err)
		return
	}
	if err := h.allowLoginAttempt(ctx, c.ClientIP(), req.Username); err != nil {
		h.recordAuthAudit(ctx, c, domain.AuthAudit{
			Username:   req.Username,
			ProviderID: req.ProviderID,
			Event:      domain.AuthAuditEventLogin,
			Method:     domain.AuthAuditMethodExternal,
			Result:     domain.AuthAuditResultFailure,
			Reason:     authAuditReason(err),
		})
		httpx.Fail(c, err)
		return
	}
	tokens, err := h.auth.LoginExternal(ctx, application.ExternalLoginInput{
		ProviderID: req.ProviderID,
		Username:   req.Username,
		Password:   req.Password,
	})
	if err != nil {
		if isAuthFailure(err) {
			_ = h.recordLoginFailure(ctx, c.ClientIP(), req.Username)
		}
		h.recordAuthAudit(ctx, c, domain.AuthAudit{
			Username:   req.Username,
			ProviderID: req.ProviderID,
			Event:      domain.AuthAuditEventLogin,
			Method:     domain.AuthAuditMethodExternal,
			Result:     domain.AuthAuditResultFailure,
			Reason:     authAuditReason(err),
		})
		httpx.Fail(c, err)
		return
	}
	if tokens != nil && tokens.MFARequired {
		_ = h.recordLoginSuccess(ctx, c.ClientIP(), req.Username)
		h.recordAuthAudit(ctx, c, domain.AuthAudit{
			Username:   req.Username,
			ProviderID: req.ProviderID,
			Event:      domain.AuthAuditEventLogin,
			Method:     domain.AuthAuditMethodExternal,
			Result:     domain.AuthAuditResultSuccess,
			Reason:     "mfa_required",
		})
		httpx.OK(c, gin.H{"mfa_required": true, "mfa_token": tokens.MFAToken})
		return
	}
	_ = h.recordLoginSuccess(ctx, c.ClientIP(), req.Username)
	h.recordAuthAudit(ctx, c, domain.AuthAudit{
		UserID:     tokenUserID(tokens.Tokens),
		Username:   tokenUsername(tokens.Tokens, req.Username),
		ProviderID: req.ProviderID,
		Event:      domain.AuthAuditEventLogin,
		Method:     domain.AuthAuditMethodExternal,
		Result:     domain.AuthAuditResultSuccess,
	})
	h.setAuthCookies(c, tokens.Tokens)
	httpx.OK(c, tokens.Tokens)
}

// ListLoginProviders 返回已启用的企业身份源列表。
func (h *Handler) ListLoginProviders(c *gin.Context) {
	if h.auth == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "authentication is not enabled")
		return
	}
	httpx.OK(c, gin.H{"providers": h.auth.ListIdentityProviders()})
}

// OAuthAuthorize 发起 OAuth2/OIDC 授权，返回跳转 URL。
func (h *Handler) OAuthAuthorize(c *gin.Context) {
	if h.auth == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "authentication is not enabled")
		return
	}
	providerID := c.Param("provider_id")
	if err := h.requireLoginIP(c); err != nil {
		httpx.Fail(c, err)
		return
	}
	url, state, err := h.auth.OAuthAuthorizeURLWithContext(c.Request.Context(), application.OAuthAuthorizeInput{
		ProviderID: providerID,
		ClientIP:   c.ClientIP(),
		UserAgent:  c.Request.UserAgent(),
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"authorization_url": url, "state": state})
}

// OAuthCallback 处理 OAuth2/OIDC 授权码回调。
func (h *Handler) OAuthCallback(c *gin.Context) {
	if h.auth == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "authentication is not enabled")
		return
	}
	providerID := c.Param("provider_id")
	code := c.Query("code")
	state := c.Query("state")
	if code == "" {
		var req oauthCallbackRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			httpx.FailWith(c, apperr.CodeInvalidArgument, "code is required")
			return
		}
		providerID = req.ProviderID
		code = req.Code
		state = req.State
	}
	if err := h.requireLoginIP(c); err != nil {
		h.recordAuthAudit(c.Request.Context(), c, domain.AuthAudit{
			ProviderID: providerID,
			Event:      domain.AuthAuditEventLogin,
			Method:     domain.AuthAuditMethodOAuth,
			Result:     domain.AuthAuditResultFailure,
			Reason:     authAuditReason(err),
		})
		httpx.Fail(c, err)
		return
	}
	tokens, err := h.auth.LoginOAuthCallback(c.Request.Context(), application.OAuthCallbackInput{
		ProviderID: providerID,
		Code:       code,
		State:      state,
		ClientIP:   c.ClientIP(),
		UserAgent:  c.Request.UserAgent(),
	})
	if err != nil {
		h.recordAuthAudit(c.Request.Context(), c, domain.AuthAudit{
			ProviderID: providerID,
			Event:      domain.AuthAuditEventLogin,
			Method:     domain.AuthAuditMethodOAuth,
			Result:     domain.AuthAuditResultFailure,
			Reason:     authAuditReason(err),
		})
		httpx.Fail(c, err)
		return
	}
	if tokens != nil && tokens.MFARequired {
		h.recordAuthAudit(c.Request.Context(), c, domain.AuthAudit{
			ProviderID: providerID,
			Event:      domain.AuthAuditEventLogin,
			Method:     domain.AuthAuditMethodOAuth,
			Result:     domain.AuthAuditResultSuccess,
			Reason:     "mfa_required",
		})
		httpx.OK(c, gin.H{"mfa_required": true, "mfa_token": tokens.MFAToken})
		return
	}
	h.recordAuthAudit(c.Request.Context(), c, domain.AuthAudit{
		UserID:     tokenUserID(tokens.Tokens),
		Username:   tokenUsername(tokens.Tokens, ""),
		ProviderID: providerID,
		Event:      domain.AuthAuditEventLogin,
		Method:     domain.AuthAuditMethodOAuth,
		Result:     domain.AuthAuditResultSuccess,
	})
	h.setAuthCookies(c, tokens.Tokens)
	httpx.OK(c, tokens.Tokens)
}

// refreshRequest 是 /api/identity/refresh 与 /api/identity/logout 的入参；
// refresh_token 可省略，缺省时服务端回退读取 httpOnly cookie（契约双通道）。
type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// Refresh 用 refresh token 换新的 token 对。
func (h *Handler) Refresh(c *gin.Context) {
	if h.auth == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "authentication is not enabled")
		return
	}
	var req refreshRequest
	// body 为空或缺字段时回退到 httpOnly cookie；绑定失败本身不再直接判错。
	_ = c.ShouldBindJSON(&req)
	refreshToken := refreshTokenFromRequest(c, strings.TrimSpace(req.RefreshToken))
	if refreshToken == "" {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "refresh_token is required")
		return
	}
	ctx := c.Request.Context()
	if err := h.requireLoginIP(c); err != nil {
		h.recordAuthAudit(ctx, c, domain.AuthAudit{
			Event:  domain.AuthAuditEventRefresh,
			Method: domain.AuthAuditMethodRefresh,
			Result: domain.AuthAuditResultFailure,
			Reason: authAuditReason(err),
		})
		httpx.Fail(c, err)
		return
	}
	if err := h.allowLoginAttempt(ctx, c.ClientIP(), ""); err != nil {
		h.recordAuthAudit(ctx, c, domain.AuthAudit{
			Event:  domain.AuthAuditEventRefresh,
			Method: domain.AuthAuditMethodRefresh,
			Result: domain.AuthAuditResultFailure,
			Reason: authAuditReason(err),
		})
		httpx.Fail(c, err)
		return
	}
	tokens, err := h.auth.Refresh(ctx, refreshToken)
	if err != nil {
		if isAuthFailure(err) {
			_ = h.recordLoginFailure(ctx, c.ClientIP(), "")
		}
		h.recordAuthAudit(ctx, c, domain.AuthAudit{
			Event:  domain.AuthAuditEventRefresh,
			Method: domain.AuthAuditMethodRefresh,
			Result: domain.AuthAuditResultFailure,
			Reason: authAuditReason(err),
		})
		httpx.Fail(c, err)
		return
	}
	h.recordAuthAudit(ctx, c, domain.AuthAudit{
		UserID:   tokenUserID(tokens),
		Username: tokenUsername(tokens, ""),
		Event:    domain.AuthAuditEventRefresh,
		Method:   domain.AuthAuditMethodRefresh,
		Result:   domain.AuthAuditResultSuccess,
	})
	h.setAuthCookies(c, tokens)
	httpx.OK(c, tokens)
}

// Logout 吊销 refresh token。
func (h *Handler) Logout(c *gin.Context) {
	if h.auth == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "authentication is not enabled")
		return
	}
	var req refreshRequest
	_ = c.ShouldBindJSON(&req)
	refreshToken := refreshTokenFromRequest(c, strings.TrimSpace(req.RefreshToken))
	if refreshToken == "" {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "refresh_token is required")
		return
	}
	if err := h.requireLoginIP(c); err != nil {
		h.recordAuthAudit(c.Request.Context(), c, domain.AuthAudit{
			Event:  domain.AuthAuditEventLogout,
			Method: domain.AuthAuditMethodRefresh,
			Result: domain.AuthAuditResultFailure,
			Reason: authAuditReason(err),
		})
		httpx.Fail(c, err)
		return
	}
	if err := h.auth.Logout(c.Request.Context(), refreshToken); err != nil {
		h.recordAuthAudit(c.Request.Context(), c, domain.AuthAudit{
			Event:  domain.AuthAuditEventLogout,
			Method: domain.AuthAuditMethodRefresh,
			Result: domain.AuthAuditResultFailure,
			Reason: authAuditReason(err),
		})
		httpx.Fail(c, err)
		return
	}
	h.recordAuthAudit(c.Request.Context(), c, domain.AuthAudit{
		Event:  domain.AuthAuditEventLogout,
		Method: domain.AuthAuditMethodRefresh,
		Result: domain.AuthAuditResultSuccess,
	})
	h.clearAuthCookies(c)
	httpx.OK(c, gin.H{"logged_out": true})
}
