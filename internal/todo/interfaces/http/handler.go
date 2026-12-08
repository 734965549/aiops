// Package http 待办聚合层 HTTP 适配（批次 W5）。
package http

import (
	"github.com/734965549/aiops/internal/todo/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	"github.com/gin-gonic/gin"
)

type Handler struct {
	svc *application.Service
}

func NewHandler(svc *application.Service) *Handler {
	return &Handler{svc: svc}
}

// Summary GET /api/todos/summary
func (h *Handler) Summary(c *gin.Context) {
	if h.svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "todo service is not enabled")
		return
	}
	userID := c.GetString(middleware.CtxKeyUserID)
	httpx.OK(c, h.svc.Summary(c.Request.Context(), userID))
}

// List GET /api/todos?category=approval&limit=20
func (h *Handler) List(c *gin.Context) {
	if h.svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "todo service is not enabled")
		return
	}
	userID := c.GetString(middleware.CtxKeyUserID)
	category := c.DefaultQuery("category", "approval")
	limit := 20
	if v := c.Query("limit"); v != "" {
		var n int
		if _, err := parseInt(v, &n); err == nil {
			limit = n
		}
	}
	items, err := h.svc.List(c.Request.Context(), userID, category, limit)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"items": items, "category": category})
}

func parseInt(v string, out *int) (int, error) {
	n := 0
	for _, ch := range v {
		if ch < '0' || ch > '9' {
			return 0, apperr.New(apperr.CodeInvalidArgument, "invalid limit")
		}
		n = n*10 + int(ch-'0')
	}
	*out = n
	return n, nil
}
