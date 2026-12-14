package http

import (
	"github.com/734965549/aiops/internal/identity/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	"github.com/gin-gonic/gin"
)

// handler_mfa.go MFA 自助管理与管理员重置端点（批次 F6d，契约 ops/auth-contract.md §10.4-10.6）。
// 自助端点作用于当前登录用户本人（user_id 取自认证上下文，不接受路径/请求体指定）；
// 秘密与备份码明文只在 enroll/confirm/regenerate 响应出现一次，不落日志。

type mfaCodeRequest struct {
	Code string `json:"code" binding:"required"`
}

func (h *Handler) mfaService() *application.MFAService {
	if h.auth == nil {
		return nil
	}
	return h.auth.MFAService()
}

// MFAStatus 查询当前用户 MFA 状态。
func (h *Handler) MFAStatus(c *gin.Context) {
	svc := h.mfaService()
	if svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "mfa is not enabled")
		return
	}
	view, err := svc.GetStatus(c.Request.Context(), c.GetString(middleware.CtxKeyUserID))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, view)
}

// MFAEnroll 生成 pending 秘密并返回扫码材料（仅此一次）。
func (h *Handler) MFAEnroll(c *gin.Context) {
	svc := h.mfaService()
	if svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "mfa is not enabled")
		return
	}
	out, err := svc.Enroll(c.Request.Context(), c.GetString(middleware.CtxKeyUserID), c.GetString(middleware.CtxKeyUsername), "aiops")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// MFAConfirm 验码启用并签发备份码（明文仅此一次）。
func (h *Handler) MFAConfirm(c *gin.Context) {
	svc := h.mfaService()
	if svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "mfa is not enabled")
		return
	}
	var req mfaCodeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "code is required")
		return
	}
	codes, err := svc.Confirm(c.Request.Context(), c.GetString(middleware.CtxKeyUserID), req.Code)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"backup_codes": codes})
}

// MFADisable 验码（TOTP 或备份码）后关闭。
func (h *Handler) MFADisable(c *gin.Context) {
	svc := h.mfaService()
	if svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "mfa is not enabled")
		return
	}
	var req mfaCodeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "code is required")
		return
	}
	if err := svc.Disable(c.Request.Context(), c.GetString(middleware.CtxKeyUserID), req.Code); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"disabled": true})
}

// MFARegenerateBackupCodes 验 TOTP 后换发新一批备份码。
func (h *Handler) MFARegenerateBackupCodes(c *gin.Context) {
	svc := h.mfaService()
	if svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "mfa is not enabled")
		return
	}
	var req mfaCodeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "code is required")
		return
	}
	codes, err := svc.RegenerateBackupCodes(c.Request.Context(), c.GetString(middleware.CtxKeyUserID), req.Code)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"backup_codes": codes})
}

// AdminResetUserMFA 管理员重置目标用户 MFA（app:identity.mfa:reset，契约 §10.6）。
func (h *Handler) AdminResetUserMFA(c *gin.Context) {
	svc := h.mfaService()
	if svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "mfa is not enabled")
		return
	}
	if err := svc.AdminReset(c.Request.Context(), c.GetString(middleware.CtxKeyUserID), c.Param("user_id")); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"reset": true})
}
