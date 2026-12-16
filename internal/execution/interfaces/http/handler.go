package http

import (
	execapp "github.com/734965549/aiops/internal/execution/application"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	"github.com/gin-gonic/gin"
	"strings"
)

// Handler Execution HTTP 层。
type Handler struct {
	tasks    *execapp.TaskService
	media    *execapp.MediumService
	specs    *execapp.CommandSpecService
	dispatch *execapp.DispatchService
	agents   *execapp.AgentService
}

// NewHandler 构造 Handler。
func NewHandler(tasks *execapp.TaskService, media *execapp.MediumService, specs *execapp.CommandSpecService, dispatch *execapp.DispatchService) *Handler {
	return &Handler{tasks: tasks, media: media, specs: specs, dispatch: dispatch}
}

// SetAgentService 注入用户侧代理管理服务（批次 3.4c 管理接口）。
func (h *Handler) SetAgentService(agents *execapp.AgentService) {
	if h == nil {
		return
	}
	h.agents = agents
}

type createTaskRequest struct {
	Name              string         `json:"name"`
	SourceType        string         `json:"source_type" binding:"required"`
	SourceID          string         `json:"source_id"`
	OperationType     string         `json:"operation_type"`
	TargetType        string         `json:"target_type"`
	TargetID          string         `json:"target_id"`
	TargetName        string         `json:"target_name"`
	Environment       string         `json:"environment"`
	Region            string         `json:"region"`
	NetworkZone       string         `json:"network_zone"`
	Parameters        map[string]any `json:"parameters"`
	RollbackPlan      map[string]any `json:"rollback_plan"`
	RiskLevel         string         `json:"risk_level"`
	RunbookTemplateID string         `json:"runbook_template_id"`
	DryRun            bool           `json:"dry_run"`
	ExecutionMode     string         `json:"execution_mode"`
	MediumID          string         `json:"medium_id"`
	CommandSpecID     string         `json:"command_spec_id"`
	Arguments         map[string]any `json:"arguments"`
}

type confirmTaskRequest struct {
	Confirm     bool   `json:"confirm"`
	ConfirmText string `json:"confirm_text"`
	// MediumID 批次 J4：可选确认时介体覆盖（仅 agent 单步非 Runbook 任务）。
	MediumID string `json:"medium_id"`
}

// CreateTask POST /api/executions/tasks
func (h *Handler) CreateTask(c *gin.Context) {
	if h.tasks == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "execution service is not enabled")
		return
	}
	var req createTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid create task request")
		return
	}
	if strings.TrimSpace(req.OperationType) == "" && strings.TrimSpace(req.RunbookTemplateID) == "" {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "operation_type or runbook_template_id is required")
		return
	}
	out, err := h.tasks.Create(c.Request.Context(), actorFromContext(c), execapp.CreateTaskInput{
		Name: req.Name, SourceType: req.SourceType, SourceID: req.SourceID,
		OperationType: req.OperationType, TargetType: req.TargetType, TargetID: req.TargetID,
		TargetName: req.TargetName, Environment: req.Environment,
		Region: req.Region, NetworkZone: req.NetworkZone,
		Parameters: req.Parameters, RollbackPlan: req.RollbackPlan, RiskLevel: req.RiskLevel,
		RunbookTemplateID: req.RunbookTemplateID, DryRun: req.DryRun,
		ExecutionMode: req.ExecutionMode, MediumID: req.MediumID,
		CommandSpecID: req.CommandSpecID, Arguments: req.Arguments,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

type taskListQuery struct {
	pagination.Query
	Status      string `form:"status"`
	SourceType  string `form:"source_type"`
	SourceID    string `form:"source_id"`
	Environment string `form:"environment"`
}

// ListTasks GET /api/executions/tasks
func (h *Handler) ListTasks(c *gin.Context) {
	if h.tasks == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "execution service is not enabled")
		return
	}
	var q taskListQuery
	_ = c.ShouldBindQuery(&q)
	q.Normalize()
	items, total, err := h.tasks.List(c.Request.Context(), execapp.TaskListQuery{
		Page: q.Page, PageSize: q.PageSize, Status: q.Status,
		SourceType: q.SourceType, SourceID: q.SourceID, Keyword: q.Keyword,
		Environment: q.Environment,
		ActorUserID: c.GetString(middleware.CtxKeyUserID),
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, pagination.NewResult(items, total, q.Query))
}

// GetTask GET /api/executions/tasks/:task_id
func (h *Handler) GetTask(c *gin.Context) {
	if h.tasks == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "execution service is not enabled")
		return
	}
	out, err := h.tasks.GetDetail(c.Request.Context(), c.Param("task_id"), c.GetString(middleware.CtxKeyUserID))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// ConfirmTask POST /api/executions/tasks/:task_id/confirm
func (h *Handler) ConfirmTask(c *gin.Context) {
	if h.tasks == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "execution service is not enabled")
		return
	}
	var req confirmTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid confirm request")
		return
	}
	out, err := h.tasks.Confirm(c.Request.Context(), c.Param("task_id"), actorFromContext(c), execapp.ConfirmTaskInput{
		Confirm: req.Confirm, ConfirmText: req.ConfirmText, MediumID: req.MediumID,
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// ExecuteTask POST /api/executions/tasks/:task_id/execute
func (h *Handler) ExecuteTask(c *gin.Context) {
	if h.tasks == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "execution service is not enabled")
		return
	}
	out, err := h.tasks.Execute(c.Request.Context(), c.Param("task_id"), actorFromContext(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

type retryStepRequest struct {
	ConfirmText string `json:"confirm_text"`
}

// RetryStep POST /api/executions/tasks/:task_id/steps/:step_id/retry
// 批次 L5d：failed 任务的未容忍失败步骤手动重试（步骤复位 pending + 任务 failed→running）；
// 权限沿用 confirm，medium 及以上风险任务必须携带 confirm_text=CONFIRM。
func (h *Handler) RetryStep(c *gin.Context) {
	if h.tasks == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "execution service is not enabled")
		return
	}
	var req retryStepRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid retry request")
		return
	}
	out, err := h.tasks.RetryStep(c.Request.Context(), c.Param("task_id"), c.Param("step_id"),
		actorFromContext(c), execapp.RetryStepInput{ConfirmText: req.ConfirmText})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// InitiateRollback POST /api/executions/tasks/:task_id/rollback
// 批次 8：failed agent 任务发起回滚——事务物化逆序回滚步骤并转 rollback_pending，
// 响应携带 executable/advisory 覆盖清单供确认 modal 知情展示。
func (h *Handler) InitiateRollback(c *gin.Context) {
	if h.tasks == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "execution service is not enabled")
		return
	}
	out, err := h.tasks.InitiateRollback(c.Request.Context(), c.Param("task_id"), actorFromContext(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// ConfirmRollback POST /api/executions/tasks/:task_id/rollback/confirm
func (h *Handler) ConfirmRollback(c *gin.Context) {
	if h.tasks == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "execution service is not enabled")
		return
	}
	var req confirmTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid confirm request")
		return
	}
	out, err := h.tasks.ConfirmRollback(c.Request.Context(), c.Param("task_id"), actorFromContext(c), req.ConfirmText)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}

// CancelRollback POST /api/executions/tasks/:task_id/rollback/cancel
func (h *Handler) CancelRollback(c *gin.Context) {
	if h.tasks == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "execution service is not enabled")
		return
	}
	out, err := h.tasks.CancelRollback(c.Request.Context(), c.Param("task_id"), actorFromContext(c))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, out)
}
