// Package http 是 Change 上下文的 HTTP 适配层（批次 W4b）。
package http

import (
	"time"

	"github.com/734965549/aiops/internal/change/application"
	"github.com/734965549/aiops/internal/change/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/pagination"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/734965549/aiops/pkg/transport/http/middleware"
	"github.com/gin-gonic/gin"
)

// Handler 变更 HTTP 层。
type Handler struct {
	svc           *application.Service
	riskModel     application.RiskAnalysisModelPort
	releaseEvents *application.ReleaseEventService
}

func NewHandler(svc *application.Service) *Handler {
	return &Handler{svc: svc}
}

// SetRiskAnalysisModel 注入风险分析模型端口（类型 b 单发，批次 W4e）。
func (h *Handler) SetRiskAnalysisModel(model application.RiskAnalysisModelPort) {
	h.riskModel = model
}

func actorFromContext(c *gin.Context) application.Actor {
	return application.Actor{
		UserID:      c.GetString(middleware.CtxKeyUserID),
		DisplayName: c.GetString(middleware.CtxKeyUsername),
	}
}

type changeRequest struct {
	Title           string `json:"title" binding:"required"`
	Description     string `json:"description"`
	ChangeType      string `json:"change_type"`
	RiskLevel       string `json:"risk_level"`
	ApplicationID   string `json:"application_id"`
	ApplicationName string `json:"application_name"`
	ResourceIDs     string `json:"resource_ids"`
	Version         string `json:"version"`
	ScheduledAt     string `json:"scheduled_at"`
	ReleasePlan     string `json:"release_plan"`
	RollbackPlan    string `json:"rollback_plan"`
	VerifyChecklist string `json:"verify_checklist"`
}

type submitApprovalRequest struct {
	ApproverIDs []string `json:"approver_ids"`
}

type transitionRequest struct {
	Status  string `json:"status" binding:"required"`
	Message string `json:"message"`
}

type reportRequest struct {
	Content string `json:"content" binding:"required"`
}

func parseScheduledAt(v string) (*time.Time, error) {
	if v == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func toInput(req changeRequest) (application.ChangeInput, error) {
	scheduledAt, err := parseScheduledAt(req.ScheduledAt)
	if err != nil {
		return application.ChangeInput{}, err
	}
	return application.ChangeInput{
		Title: req.Title, Description: req.Description, ChangeType: req.ChangeType,
		RiskLevel: req.RiskLevel, ApplicationID: req.ApplicationID, ApplicationName: req.ApplicationName,
		ResourceIDs: req.ResourceIDs, Version: req.Version, ScheduledAt: scheduledAt,
		ReleasePlan: req.ReleasePlan, RollbackPlan: req.RollbackPlan, VerifyChecklist: req.VerifyChecklist,
	}, nil
}

func changeDTO(c *domain.Change) gin.H {
	return gin.H{
		"change_id": c.ChangeID, "title": c.Title, "description": c.Description,
		"change_type": string(c.ChangeType), "risk_level": c.RiskLevel, "status": string(c.Status),
		"application_id": c.ApplicationID, "application_name": c.ApplicationName,
		"business_line": c.BusinessLine, "environment": c.Environment, "cluster": c.Cluster,
		"resource_ids": c.ResourceIDs, "version": c.Version,
		"owner_id": c.OwnerID, "owner_name": c.OwnerName, "approval_id": c.ApprovalID,
		"scheduled_at": c.ScheduledAt, "release_plan": c.ReleasePlan,
		"rollback_plan": c.RollbackPlan, "verify_checklist": c.VerifyChecklist,
		"change_report":    c.ChangeReport,
		"ai_risk_analysis": c.AIRiskAnalysis, "ai_risk_analyzed_at": c.AIRiskAnalyzedAt,
		"finished_at": c.FinishedAt,
		"created_at":  c.CreatedAt, "updated_at": c.UpdatedAt,
	}
}

func (h *Handler) unavailable(c *gin.Context) bool {
	if h.svc == nil {
		httpx.FailWith(c, apperr.CodeUnavailable, "change service is not enabled")
		return true
	}
	return false
}

// ListChanges GET /api/changes
func (h *Handler) ListChanges(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	query := pagination.Query{}
	if err := c.ShouldBindQuery(&query); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid pagination query")
		return
	}
	query.Normalize()
	filter := application.Filter{
		Status: c.Query("status"), ChangeType: c.Query("change_type"),
		RiskLevel: c.Query("risk_level"), ApplicationID: c.Query("application_id"),
		Keyword: c.Query("keyword"), Offset: query.Offset(), Limit: query.PageSize,
		// 全局维度过滤（adr-global-context-switcher）：快照字段精确匹配，
		// 哨兵值 unknown 与其他值同等参与匹配。
		BusinessLine: c.Query("business_line"), Environment: c.Query("environment"), Cluster: c.Query("cluster"),
	}
	if c.Query("mine") == "true" {
		filter.OwnerID = actorFromContext(c).UserID
	}
	items, total, err := h.svc.List(c.Request.Context(), filter)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	out := make([]gin.H, 0, len(items))
	for i := range items {
		out = append(out, changeDTO(&items[i]))
	}
	httpx.OK(c, pagination.NewResult(out, total, query))
}

// CreateChange POST /api/changes
func (h *Handler) CreateChange(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req changeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid change payload")
		return
	}
	input, err := toInput(req)
	if err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid scheduled_at format (RFC3339)")
		return
	}
	out, err := h.svc.Create(c.Request.Context(), actorFromContext(c), input)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, changeDTO(out))
}

// GetChange GET /api/changes/:id（含事件时间线）
func (h *Handler) GetChange(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	out, err := h.svc.Get(c.Request.Context(), c.Param("id"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	dto := changeDTO(out)
	events, err := h.svc.Events(c.Request.Context(), out.ChangeID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	eventList := make([]gin.H, 0, len(events))
	for _, e := range events {
		eventList = append(eventList, gin.H{
			"event_type": e.EventType, "actor_id": e.ActorID, "actor_name": e.ActorName,
			"message": e.Message, "created_at": e.CreatedAt,
		})
	}
	dto["timeline"] = eventList
	steps, err := h.svc.Steps(c.Request.Context(), out.ChangeID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	dto["steps"] = stepDTOList(steps)
	httpx.OK(c, dto)
}

// UpdateChange PUT /api/changes/:id
func (h *Handler) UpdateChange(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req changeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid change payload")
		return
	}
	input, err := toInput(req)
	if err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid scheduled_at format (RFC3339)")
		return
	}
	out, err := h.svc.Update(c.Request.Context(), actorFromContext(c), c.Param("id"), input)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, changeDTO(out))
}

// SubmitApproval POST /api/changes/:id/submit-approval
func (h *Handler) SubmitApproval(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req submitApprovalRequest
	// approver_ids 可空（开放审批），body 也可空。
	_ = c.ShouldBindJSON(&req)
	out, err := h.svc.SubmitApproval(c.Request.Context(), actorFromContext(c), c.Param("id"), req.ApproverIDs)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, changeDTO(out))
}

// TransitionChange POST /api/changes/:id/transition
func (h *Handler) TransitionChange(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req transitionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid transition payload")
		return
	}
	out, err := h.svc.Transition(c.Request.Context(), actorFromContext(c), c.Param("id"), req.Status, req.Message)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, changeDTO(out))
}

// RecordReport POST /api/changes/:id/report
func (h *Handler) RecordReport(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req reportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid report payload")
		return
	}
	out, err := h.svc.RecordReport(c.Request.Context(), actorFromContext(c), c.Param("id"), req.Content)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, changeDTO(out))
}

func stepDTOList(steps []domain.ReleaseStep) []gin.H {
	out := make([]gin.H, 0, len(steps))
	for _, st := range steps {
		out = append(out, gin.H{
			"step_no": st.StepNo, "name": st.Name, "batch_label": st.BatchLabel,
			"pause_before": st.PauseBefore, "status": string(st.Status),
			"runbook_template_id": st.RunbookTemplateID, "exec_task_id": st.ExecTaskID,
			"target_type": st.TargetType, "target_id": st.TargetID, "target_name": st.TargetName,
			"completed_at": st.CompletedAt,
		})
	}
	return out
}

type defineStepsRequest struct {
	Steps []application.StepInput `json:"steps" binding:"required"`
}

// DefineSteps PUT /api/changes/:id/steps
func (h *Handler) DefineSteps(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	var req defineStepsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid steps payload")
		return
	}
	steps, err := h.svc.DefineSteps(c.Request.Context(), actorFromContext(c), c.Param("id"), req.Steps)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"steps": stepDTOList(steps)})
}

// CompleteStep POST /api/changes/:id/steps/:step_no/complete
func (h *Handler) CompleteStep(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	stepNo, ok := parseStepNo(c)
	if !ok {
		return
	}
	steps, err := h.svc.CompleteStep(c.Request.Context(), actorFromContext(c), c.Param("id"), stepNo)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"steps": stepDTOList(steps)})
}

// ResumeStep POST /api/changes/:id/steps/:step_no/resume
func (h *Handler) ResumeStep(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	stepNo, ok := parseStepNo(c)
	if !ok {
		return
	}
	steps, err := h.svc.ResumeStep(c.Request.Context(), actorFromContext(c), c.Param("id"), stepNo)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, gin.H{"steps": stepDTOList(steps)})
}

func parseStepNo(c *gin.Context) (int, bool) {
	var v struct {
		StepNo int `uri:"step_no"`
	}
	if err := c.ShouldBindUri(&v); err != nil || v.StepNo <= 0 {
		httpx.FailWith(c, apperr.CodeInvalidArgument, "invalid step_no")
		return 0, false
	}
	return v.StepNo, true
}

// AnalyzeRisk POST /api/changes/:id/analyze-risk（批次 W4e）
func (h *Handler) AnalyzeRisk(c *gin.Context) {
	if h.unavailable(c) {
		return
	}
	out, err := h.svc.AnalyzeRisk(c.Request.Context(), actorFromContext(c), c.Param("id"), h.riskModel)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.OK(c, changeDTO(out))
}
