package http

import (
	assetapp "github.com/734965549/aiops/internal/asset/application"
	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
)

// 数据库账号归属登记 HTTP 端点（证据完备性 P1-7，design §5.5）：
// 候选人共现候选的人工确认/拒绝工作流 + DBA/运维直接登记（T4）。

type rejectDBAccountAttributionRequest struct {
	Reason string `json:"reason"`
}

type registerDBAccountAttributionRequest struct {
	IntegrationAccountID string `json:"integration_account_id" binding:"required"`
	Region               string `json:"region"`
	InstanceID           string `json:"instance_id" binding:"required"`
	AccountName          string `json:"account_name" binding:"required"`
	DatabaseName         string `json:"database_name"`
	ClusterName          string `json:"cluster_name"`
	Namespace            string `json:"namespace"`
	WorkloadKind         string `json:"workload_kind"`
	WorkloadName         string `json:"workload_name"`
	ApplicationID        string `json:"application_id"`
	IsShared             bool   `json:"is_shared"`
	Note                 string `json:"note"`
}

// ListDBAccountAttributions GET /api/assets/db-account-attributions
func (h *Handler) ListDBAccountAttributions(c *gin.Context) {
	if h.dbAccountAttributions == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "db account attribution service is not enabled")
		return
	}
	var q pagination.Query
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	items, total, err := h.dbAccountAttributions.ListAttributions(c.Request.Context(), domain.DBAccountAttributionFilter{
		InstanceID: c.Query("instance_id"), Status: c.Query("status"), Keyword: c.Query("keyword"),
		Page: q.Page, PageSize: q.PageSize,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, pagination.NewResult(items, total, q))
}

// ConfirmDBAccountAttribution POST /api/assets/db-account-attributions/:attribution_id/confirm
func (h *Handler) ConfirmDBAccountAttribution(c *gin.Context) {
	if h.dbAccountAttributions == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "db account attribution service is not enabled")
		return
	}
	var req registerDBAccountAttributionNoteRequest
	_ = c.ShouldBindJSON(&req)
	if err := h.dbAccountAttributions.ConfirmAttribution(c.Request.Context(), c.Param("attribution_id"), actorFromContext(c).UserID, req.Note); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"attribution_id": c.Param("attribution_id"), "status": domain.DBAccountAttributionStatusConfirmed})
}

type registerDBAccountAttributionNoteRequest struct {
	Note string `json:"note"`
}

// RejectDBAccountAttribution POST /api/assets/db-account-attributions/:attribution_id/reject
func (h *Handler) RejectDBAccountAttribution(c *gin.Context) {
	if h.dbAccountAttributions == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "db account attribution service is not enabled")
		return
	}
	var req rejectDBAccountAttributionRequest
	_ = c.ShouldBindJSON(&req)
	if err := h.dbAccountAttributions.RejectAttribution(c.Request.Context(), c.Param("attribution_id"), actorFromContext(c).UserID, req.Reason); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"attribution_id": c.Param("attribution_id"), "status": domain.DBAccountAttributionStatusRejected})
}

// RegisterDBAccountAttribution POST /api/assets/db-account-attributions
// 人工登记归属（T4）：登记人即核实人，直接生效。
func (h *Handler) RegisterDBAccountAttribution(c *gin.Context) {
	if h.dbAccountAttributions == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "db account attribution service is not enabled")
		return
	}
	var req registerDBAccountAttributionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid db account attribution payload")
		return
	}
	err := h.dbAccountAttributions.RegisterManualAttribution(c.Request.Context(), domain.DBAccountAttribution{
		IntegrationAccountID: req.IntegrationAccountID, Region: req.Region, InstanceID: req.InstanceID,
		AccountName: req.AccountName, DatabaseName: req.DatabaseName,
		ClusterName: req.ClusterName, Namespace: req.Namespace, WorkloadKind: req.WorkloadKind, WorkloadName: req.WorkloadName,
		ApplicationID: req.ApplicationID, IsShared: req.IsShared, Note: req.Note,
	}, actorFromContext(c).UserID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"registered": true})
}

// SetDBAccountAttributionService 装配数据库账号归属用例；未装配时对应端点 fail-closed。
func (h *Handler) SetDBAccountAttributionService(service *assetapp.DBAccountAttributionService) {
	if h != nil {
		h.dbAccountAttributions = service
	}
}
