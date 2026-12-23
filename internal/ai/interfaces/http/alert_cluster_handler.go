package http

import (
	aiapp "github.com/734965549/aiops/internal/ai/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	"github.com/gin-gonic/gin"
)

type alertClusterRequest struct {
	AlertID       string `json:"alert_id"`
	WindowMinutes int    `json:"window_minutes"`
	MaxAlerts     int    `json:"max_alerts"`
}

// AnalyzeAlertCluster POST /api/ai/alert-cluster-analysis
// 按锚定告警聚合窗口内相关告警并计算 CMDB T1+ 拓扑爆炸半径（只读，模型不参与）。
func (h *Handler) AnalyzeAlertCluster(c *gin.Context) {
	if h.alertCluster == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "alert cluster analysis service is not enabled")
		return
	}
	var req alertClusterRequest
	if err := httpx.BindJSON(c, &req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "alert_id is required")
		return
	}
	out, err := h.alertCluster.AnalyzeCluster(c.Request.Context(), c.GetString(middleware.CtxKeyUserID), aiapp.AlertClusterInput{
		AlertID: req.AlertID, WindowMinutes: req.WindowMinutes, MaxAlerts: req.MaxAlerts,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}
