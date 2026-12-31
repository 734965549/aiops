package http

import (
	"strings"
	"time"

	"github.com/734965549/aiops/internal/change/application"
	"github.com/734965549/aiops/internal/change/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
)

// SetReleaseEventService 注入发版事件服务（步骤 12.2）。
func (h *Handler) SetReleaseEventService(svc *application.ReleaseEventService) {
	h.releaseEvents = svc
}

func releaseEventDTO(e *domain.ReleaseEvent) gin.H {
	imagesBefore := e.ImagesBefore
	if imagesBefore == nil {
		imagesBefore = []string{}
	}
	imagesAfter := e.ImagesAfter
	if imagesAfter == nil {
		imagesAfter = []string{}
	}
	return gin.H{
		"event_id": e.EventID, "source_id": e.SourceID, "external_id": e.ExternalID,
		"application_id": e.ApplicationID, "service_name": e.ServiceName, "environment": e.Environment,
		"cluster_id": e.ClusterID, "namespace": e.Namespace,
		"workload_kind": e.WorkloadKind, "workload_name": e.WorkloadName,
		"images_before": imagesBefore, "images_after": imagesAfter,
		"kind": string(e.Kind), "started_at": e.StartedAt, "finished_at": e.FinishedAt,
		"status": string(e.Status), "operator_name": e.OperatorName,
		"commit_id": e.CommitID, "change_url": e.ChangeURL, "change_id": e.ChangeID,
		"origin": string(e.Origin), "created_at": e.CreatedAt, "updated_at": e.UpdatedAt,
	}
}

func parseReleaseEventQueryTime(value string) (*time.Time, error) {
	v := strings.TrimSpace(value)
	if v == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil, err
	}
	utc := parsed.UTC()
	return &utc, nil
}

// ListReleaseEvents GET /api/changes/release-events
func (h *Handler) ListReleaseEvents(c *gin.Context) {
	if h.releaseEvents == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "release event service is not enabled")
		return
	}
	query := pagination.Query{}
	if err := c.ShouldBindQuery(&query); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid pagination query")
		return
	}
	query.Normalize()
	startedFrom, err := parseReleaseEventQueryTime(c.Query("started_from"))
	if err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid started_from (RFC3339)")
		return
	}
	startedTo, err := parseReleaseEventQueryTime(c.Query("started_to"))
	if err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid started_to (RFC3339)")
		return
	}
	filter := application.ReleaseEventFilter{
		ServiceName: c.Query("service_name"), Environment: c.Query("environment"),
		ClusterID: c.Query("cluster_id"), Namespace: c.Query("namespace"),
		WorkloadKind: c.Query("workload_kind"), WorkloadName: c.Query("workload_name"),
		ApplicationID: c.Query("application_id"), Kind: c.Query("kind"),
		Status: c.Query("status"), Origin: c.Query("origin"),
		StartedFrom: startedFrom, StartedTo: startedTo,
		Offset: query.Offset(), Limit: query.PageSize,
	}
	result, err := h.releaseEvents.ListReleaseEvents(c.Request.Context(), filter)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	out := make([]gin.H, 0, len(result.Items))
	for i := range result.Items {
		out = append(out, releaseEventDTO(&result.Items[i]))
	}
	pageData := pagination.NewResult(out, result.Total, query)
	httpx.OK(c, gin.H{
		"items": pageData.Items, "total": pageData.Total, "page": pageData.Page, "page_size": pageData.PageSize,
		"last_success_at": result.LastSuccessAt, "stale": result.Stale,
	})
}

type manualReleaseEventRequest struct {
	ExternalID    string   `json:"external_id"`
	ApplicationID string   `json:"application_id"`
	ServiceName   string   `json:"service_name" binding:"required"`
	Environment   string   `json:"environment"`
	ClusterID     string   `json:"cluster_id"`
	Namespace     string   `json:"namespace"`
	WorkloadKind  string   `json:"workload_kind"`
	WorkloadName  string   `json:"workload_name"`
	ImagesBefore  []string `json:"images_before"`
	ImagesAfter   []string `json:"images_after"`
	Kind          string   `json:"kind"`
	StartedAt     string   `json:"started_at" binding:"required"`
	FinishedAt    string   `json:"finished_at"`
	Status        string   `json:"status"`
	OperatorName  string   `json:"operator_name"`
	CommitID      string   `json:"commit_id"`
	ChangeURL     string   `json:"change_url"`
	ChangeID      string   `json:"change_id"`
}

// CreateManualReleaseEvent POST /api/changes/release-events（手工补录，支持过去时间）
func (h *Handler) CreateManualReleaseEvent(c *gin.Context) {
	if h.releaseEvents == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "release event service is not enabled")
		return
	}
	var req manualReleaseEventRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid release event payload")
		return
	}
	startedAt, err := time.Parse(time.RFC3339, strings.TrimSpace(req.StartedAt))
	if err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid started_at (RFC3339)")
		return
	}
	var finishedAt *time.Time
	if v := strings.TrimSpace(req.FinishedAt); v != "" {
		parsed, parseErr := time.Parse(time.RFC3339, v)
		if parseErr != nil {
			httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid finished_at (RFC3339)")
			return
		}
		utc := parsed.UTC()
		finishedAt = &utc
	}
	event, err := h.releaseEvents.CreateManualReleaseEvent(c.Request.Context(), actorFromContext(c), application.ManualReleaseEventInput{
		ExternalID: req.ExternalID, ApplicationID: req.ApplicationID, ServiceName: req.ServiceName,
		Environment: req.Environment, ClusterID: req.ClusterID, Namespace: req.Namespace,
		WorkloadKind: req.WorkloadKind, WorkloadName: req.WorkloadName,
		ImagesBefore: req.ImagesBefore, ImagesAfter: req.ImagesAfter,
		Kind: req.Kind, StartedAt: startedAt.UTC(), FinishedAt: finishedAt, Status: req.Status,
		OperatorName: req.OperatorName, CommitID: req.CommitID, ChangeURL: req.ChangeURL, ChangeID: req.ChangeID,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, releaseEventDTO(event))
}

// GetReleaseEventObservation GET /api/changes/release-events/:event_id/observation
func (h *Handler) GetReleaseEventObservation(c *gin.Context) {
	if h.releaseEvents == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "release event service is not enabled")
		return
	}
	obs, err := h.releaseEvents.GetReleaseObservation(c.Request.Context(), c.Param("event_id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, obs)
}
