package http

import (
	assetapp "github.com/734965549/aiops/internal/asset/application"
	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
)

// SetDBDirectCredentialService 装配数据库直连凭据用例；未装配时对应端点 fail-closed。
func (h *Handler) SetDBDirectCredentialService(service *assetapp.DBDirectCredentialService) {
	if h != nil {
		h.dbDirectCredentials = service
	}
}

// 数据库只读直连凭据登记 HTTP 端点（证据完备性 P2-2，design §6.4/§11）。
// 响应只回坐标元数据与 has_credential——口令永不回显（登记后连掩码值都没有，
// 因为掩码本身也是口令派生信息，本表不存）。

type upsertDBDirectCredentialRequest struct {
	IntegrationAccountID string `json:"integration_account_id" binding:"required"`
	Region               string `json:"region"`
	InstanceID           string `json:"instance_id" binding:"required"`
	ResourceID           string `json:"resource_id"`
	Host                 string `json:"host" binding:"required"`
	Port                 int    `json:"port" binding:"required"`
	DBName               string `json:"dbname" binding:"required"`
	Username             string `json:"username" binding:"required"`
	Password             string `json:"password"`
	Enabled              *bool  `json:"enabled"`
	Note                 string `json:"note"`
}

// ListDBDirectCredentials GET /api/assets/db-direct-credentials
func (h *Handler) ListDBDirectCredentials(c *gin.Context) {
	if h.dbDirectCredentials == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "db direct credential service is not enabled")
		return
	}
	var q pagination.Query
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	items, total, err := h.dbDirectCredentials.ListCredentials(c.Request.Context(), domain.DBDirectCredentialFilter{
		InstanceID: c.Query("instance_id"), Keyword: c.Query("keyword"),
		Page: q.Page, PageSize: q.PageSize,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, pagination.NewResult(items, total, q))
}

// UpsertDBDirectCredential POST /api/assets/db-direct-credentials
func (h *Handler) UpsertDBDirectCredential(c *gin.Context) {
	if h.dbDirectCredentials == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "db direct credential service is not enabled")
		return
	}
	var req upsertDBDirectCredentialRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid db direct credential payload")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	saved, err := h.dbDirectCredentials.UpsertCredential(c.Request.Context(), assetapp.DBDirectCredentialInput{
		IntegrationAccountID: req.IntegrationAccountID, Region: req.Region,
		InstanceID: req.InstanceID, ResourceID: req.ResourceID,
		Host: req.Host, Port: req.Port, DBName: req.DBName, Username: req.Username,
		Password: req.Password, Enabled: enabled, Note: req.Note,
	}, actorFromContext(c).UserID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, saved)
}

// DeleteDBDirectCredential DELETE /api/assets/db-direct-credentials/:credential_id
func (h *Handler) DeleteDBDirectCredential(c *gin.Context) {
	if h.dbDirectCredentials == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "db direct credential service is not enabled")
		return
	}
	if err := h.dbDirectCredentials.DeleteCredential(c.Request.Context(), c.Param("credential_id"), actorFromContext(c).UserID); err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"credential_id": c.Param("credential_id"), "deleted": true})
}

// TestDBDirectCredential POST /api/assets/db-direct-credentials/:credential_id/test
func (h *Handler) TestDBDirectCredential(c *gin.Context) {
	if h.dbDirectCredentials == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "db direct credential service is not enabled")
		return
	}
	result, err := h.dbDirectCredentials.TestConnection(c.Request.Context(), c.Param("credential_id"), actorFromContext(c).UserID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{
		"credential_id": c.Param("credential_id"),
		"status":        result.Status, "detail": result.Detail,
	})
}
