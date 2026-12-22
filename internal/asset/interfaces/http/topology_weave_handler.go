package http

import (
	assetapp "github.com/734965549/aiops/internal/asset/application"
	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/gin-gonic/gin"
)

// 编织批次 HTTP 端点（adr-huawei-native-first-sync W3）。
// 手动触发始终可用（前提是有启用中的类型 b 模型）——config 的 weave_enabled
// 只门控周期触发，不门控手动触发（ADR Q5：默认关闭，手动触发先行）。

func (h *Handler) weaveService() *assetapp.TopologyWeaveService {
	if h == nil {
		return nil
	}
	return h.topologyWeave
}

// weaveRunDTO 批次记录响应投影（与迁移 0120 审计列一一对应）。
type weaveRunDTO struct {
	RunID               string  `json:"run_id"`
	TriggerType         string  `json:"trigger_type"`
	Status              string  `json:"status"`
	ProviderID          string  `json:"provider_id"`
	Model               string  `json:"model"`
	ResourceCount       int     `json:"resource_count"`
	BatchCount          int     `json:"batch_count"`
	BatchOffset         int     `json:"batch_offset"`
	BatchesCompleted    int     `json:"batches_completed"`
	BatchesFailed       int     `json:"batches_failed"`
	BatchesCapped       int     `json:"batches_capped"`
	TokensUsed          int     `json:"tokens_used"`
	EdgesVerified       int     `json:"edges_verified"`
	EdgesInferred       int     `json:"edges_inferred"`
	EdgesHypothesis     int     `json:"edges_hypothesis"`
	EdgesDroppedInvalid int     `json:"edges_dropped_invalid"`
	EdgesConflictYield  int     `json:"edges_conflict_yield"`
	EdgesAlreadyPresent int     `json:"edges_already_present"`
	Message             string  `json:"message"`
	TriggeredBy         string  `json:"triggered_by"`
	StartedAt           string  `json:"started_at"`
	FinishedAt          *string `json:"finished_at"`
	RolledBackAt        *string `json:"rolled_back_at"`
	RolledBackBy        string  `json:"rolled_back_by"`
}

func toWeaveRunDTO(run *domain.TopologyWeaveRun) weaveRunDTO {
	dto := weaveRunDTO{
		RunID: run.RunID, TriggerType: run.TriggerType, Status: run.Status,
		ProviderID: run.ProviderID, Model: run.Model,
		ResourceCount: run.ResourceCount, BatchCount: run.BatchCount, BatchOffset: run.BatchOffset,
		BatchesCompleted: run.BatchesCompleted, BatchesFailed: run.BatchesFailed,
		BatchesCapped: run.BatchesCapped, TokensUsed: run.TokensUsed,
		EdgesVerified: run.EdgesVerified, EdgesInferred: run.EdgesInferred,
		EdgesHypothesis: run.EdgesHypothesis, EdgesDroppedInvalid: run.EdgesDroppedInvalid,
		EdgesConflictYield: run.EdgesConflictYield, EdgesAlreadyPresent: run.EdgesAlreadyPresent,
		Message: run.Message, TriggeredBy: run.TriggeredBy,
		StartedAt: run.StartedAt.UTC().Format("2006-01-02T15:04:05Z"),
	}
	if run.FinishedAt != nil {
		finished := run.FinishedAt.UTC().Format("2006-01-02T15:04:05Z")
		dto.FinishedAt = &finished
	}
	if run.RolledBackAt != nil {
		rolled := run.RolledBackAt.UTC().Format("2006-01-02T15:04:05Z")
		dto.RolledBackAt = &rolled
	}
	dto.RolledBackBy = run.RolledBackBy
	return dto
}

// TriggerTopologyWeave POST /api/assets/topology/weave-runs
// 手动触发一轮编织：立即返回 running 批次记录，后台执行（与云同步触发同一范式）。
func (h *Handler) TriggerTopologyWeave(c *gin.Context) {
	svc := h.weaveService()
	if svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "topology weave is not enabled")
		return
	}
	run, err := svc.TriggerWeave(c.Request.Context(), actorFromContext(c), assetapp.TriggerWeaveInput{})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, toWeaveRunDTO(run))
}

// ListTopologyWeaveRuns GET /api/assets/topology/weave-runs
func (h *Handler) ListTopologyWeaveRuns(c *gin.Context) {
	svc := h.weaveService()
	if svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "topology weave is not enabled")
		return
	}
	var q struct {
		pagination.Query
		Status string `form:"status"`
	}
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	runs, total, err := svc.ListWeaveRuns(c.Request.Context(), assetapp.WeaveRunListQuery{
		Page: q.Page, PageSize: q.PageSize, Status: q.Status,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	items := make([]weaveRunDTO, 0, len(runs))
	for i := range runs {
		items = append(items, toWeaveRunDTO(&runs[i]))
	}
	httpx.OK(c, pagination.NewResult(items, total, q.Query))
}

// RollbackTopologyWeave POST /api/assets/topology/weave-runs/:run_id/rollback
// 按批次回滚：删除该批次产出的全部编织边，批次行留痕（adr-huawei-native-first-sync W5）。
// running 批次拒绝（FAILED_PRECONDITION）；重复回滚幂等返回，edges_deleted=0。
func (h *Handler) RollbackTopologyWeave(c *gin.Context) {
	svc := h.weaveService()
	if svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "topology weave is not enabled")
		return
	}
	result, err := svc.RollbackWeaveRun(c.Request.Context(), c.Param("run_id"), actorFromContext(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{
		"run":                 toWeaveRunDTO(result.Run),
		"edges_deleted":       result.EdgesDeleted,
		"already_rolled_back": result.AlreadyRolledBack,
	})
}
