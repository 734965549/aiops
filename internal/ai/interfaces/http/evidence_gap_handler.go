package http

import (
	"context"
	"strconv"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	"github.com/gin-gonic/gin"
)

// EvidenceGapUseCase 是证据缺口聚合用例端口（*application.EvidenceGapService 实现）。
type EvidenceGapUseCase interface {
	Summary(ctx context.Context, windowHours int) (*aiapp.EvidenceGapSummary, error)
	Details(ctx context.Context, gapCode string, windowHours, limit, offset int) ([]aiapp.EvidenceGapOccurrence, int64, error)
	ProbeTargets(ctx context.Context, gapCode string) ([]aiapp.EvidenceGapProbeTarget, error)
}

// EvidenceGapNarrativeUseCase 是缺口整改叙述用例端口（*application.EvidenceGapNarrativeService 实现）。
type EvidenceGapNarrativeUseCase interface {
	Generate(ctx context.Context, windowHours int) (*aiapp.EvidenceGapNarrative, error)
}

// EvidenceGapRemediationUseCase 是缺口整改转执行用例端口（批次 F5）。
type EvidenceGapRemediationUseCase interface {
	CreateExecution(ctx context.Context, actorUserID string, in aiapp.CreateRemediationExecutionInput) (*aiapp.CreateRemediationExecutionResult, error)
}

// EvidenceGapHandler 证据缺口聚合视图 HTTP 层（鉴权 app:ai:evidence-gaps:read，只读不写审计；
// 转执行写路径走 app:executions:create 鉴权并写审计，批次 F5）。
type EvidenceGapHandler struct {
	gaps        EvidenceGapUseCase
	narrative   EvidenceGapNarrativeUseCase
	remediation EvidenceGapRemediationUseCase
}

func NewEvidenceGapHandler(gaps EvidenceGapUseCase) *EvidenceGapHandler {
	return &EvidenceGapHandler{gaps: gaps}
}

// SetNarrativeUseCase 注入叙述用例（批次 G5）；未注入时 narrative 路由返回 503。
func (h *EvidenceGapHandler) SetNarrativeUseCase(narrative EvidenceGapNarrativeUseCase) {
	h.narrative = narrative
}

// SetRemediationUseCase 注入整改转执行用例（批次 F5）；未注入时该路由返回 503。
func (h *EvidenceGapHandler) SetRemediationUseCase(remediation EvidenceGapRemediationUseCase) {
	h.remediation = remediation
}

func (h *EvidenceGapHandler) service() (EvidenceGapUseCase, bool) {
	if h == nil || h.gaps == nil {
		return nil, false
	}
	return h.gaps, true
}

func parseWindowHours(c *gin.Context) (int, bool) {
	raw := strings.TrimSpace(c.Query("window_hours"))
	if raw == "" {
		return 168, true
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "window_hours must be an integer")
		return 0, false
	}
	return parsed, true
}

// Summary GET /api/ai/evidence-gaps/summary?window_hours=168
func (h *EvidenceGapHandler) Summary(c *gin.Context) {
	svc, ok := h.service()
	if !ok {
		httpx.FailWith(c, apperr.CodeUnavailable, "evidence gap service is not enabled")
		return
	}
	windowHours, valid := parseWindowHours(c)
	if !valid {
		return
	}
	summary, err := svc.Summary(c.Request.Context(), windowHours)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, summary)
}

// Details GET /api/ai/evidence-gaps/details?gap_code=&window_hours=&limit=&offset=
func (h *EvidenceGapHandler) Details(c *gin.Context) {
	svc, ok := h.service()
	if !ok {
		httpx.FailWith(c, apperr.CodeUnavailable, "evidence gap service is not enabled")
		return
	}
	gapCode := strings.TrimSpace(c.Query("gap_code"))
	if gapCode == "" {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "gap_code is required")
		return
	}
	windowHours, valid := parseWindowHours(c)
	if !valid {
		return
	}
	limit, offset := 0, 0
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			httpx.FailWith(c, apperr.CodeInvalidArgument, "limit must be an integer")
			return
		}
		limit = parsed
	}
	if raw := strings.TrimSpace(c.Query("offset")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			httpx.FailWith(c, apperr.CodeInvalidArgument, "offset must be an integer")
			return
		}
		offset = parsed
	}
	rows, total, err := svc.Details(c.Request.Context(), gapCode, windowHours, limit, offset)
	if err != nil {
		if aiapp.EvidenceGapUnknownCodeError(err) {
			httpx.FailWith(c, apperr.CodeInvalidArgument, "unknown evidence gap code")
			return
		}
		httpx.Fail(c, err)
		return
	}
	probeTargets, err := svc.ProbeTargets(c.Request.Context(), gapCode)
	if err != nil {
		if aiapp.EvidenceGapUnknownCodeError(err) {
			httpx.FailWith(c, apperr.CodeInvalidArgument, "unknown evidence gap code")
			return
		}
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"items": rows, "total": total, "gap_code": gapCode, "window_hours": windowHours, "probe_targets": probeTargets})
}

type createRemediationExecutionRequest struct {
	GapCode    string   `json:"gap_code" binding:"required"`
	TargetKeys []string `json:"target_keys"`
}

// CreateRemediationExecution POST /api/ai/evidence-gaps/remediation-executions（批次 F5，验收 9.31）。
// 一键转执行：requires_execution=true 的缺口生成 simulated 模式 custom 待确认任务，
// 跟踪人工变更的确认/审计闭环（不跳过 Execution 状态机；平台无云管理面写能力，
// 任务参数明文标注 manual_execution，真实验证由周期探测独立完成）。
func (h *EvidenceGapHandler) CreateRemediationExecution(c *gin.Context) {
	if h == nil || h.remediation == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "gap remediation execution service is not enabled")
		return
	}
	var req createRemediationExecutionRequest
	if err := httpx.BindJSON(c, &req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid remediation execution request")
		return
	}
	result, err := h.remediation.CreateExecution(c.Request.Context(), c.GetString(middleware.CtxKeyUserID), aiapp.CreateRemediationExecutionInput{
		GapCode:    req.GapCode,
		TargetKeys: req.TargetKeys,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, result)
}

// Narrative GET /api/ai/evidence-gaps/narrative?window_hours=168
// 类型 b 结构化单发叙述（批次 G5）：降级走响应字段语义，端点本身不因模型不可用而失败。
func (h *EvidenceGapHandler) Narrative(c *gin.Context) {
	if h == nil || h.narrative == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "evidence gap narrative service is not enabled")
		return
	}
	windowHours, valid := parseWindowHours(c)
	if !valid {
		return
	}
	narrative, err := h.narrative.Generate(c.Request.Context(), windowHours)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, narrative)
}
