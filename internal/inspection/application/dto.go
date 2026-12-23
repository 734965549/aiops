package application

import (
	"strings"
	"time"

	"github.com/734965549/aiops/internal/inspection/domain"
	"github.com/734965549/aiops/pkg/metricstats"
)

type PolicyScopeDTO struct {
	Environment    string   `json:"environment"`
	AccountID      string   `json:"account_id"`
	Provider       string   `json:"provider"`
	ApplicationIDs []string `json:"application_ids"`
	ResourceTypes  []string `json:"resource_types"`
}

type PolicyDTO struct {
	PolicyID             string         `json:"policy_id"`
	Name                 string         `json:"name"`
	Enabled              bool           `json:"enabled"`
	Schedule             string         `json:"schedule"`
	Scope                PolicyScopeDTO `json:"scope"`
	Checks               []string       `json:"checks"`
	AgentProfile         string         `json:"agent_profile"`
	NotificationPolicyID string         `json:"notification_policy_id,omitempty"`
	NotifyEnabled        bool           `json:"notify_enabled"`
	NotifyChannelID      string         `json:"notify_channel_id,omitempty"`
	NotifyTemplateID     string         `json:"notify_template_id,omitempty"`
	CreatedAt            int64          `json:"created_at"`
	UpdatedAt            int64          `json:"updated_at"`
}

type TimelineEventDTO struct {
	TS     int64  `json:"ts"`
	Event  string `json:"event"`
	Detail string `json:"detail,omitempty"`
}

type RunDTO struct {
	RunID       string             `json:"run_id"`
	PolicyID    string             `json:"policy_id"`
	Status      string             `json:"status"`
	TriggerType string             `json:"trigger_type"`
	Summary     string             `json:"summary"`
	Timeline    []TimelineEventDTO `json:"timeline"`
	// AnalysisMode 为分析路径派生展示字段（批次 N1）：ai/rule/rule_fallback；
	// 批次前历史运行无 analysis_completed 事件时为空，如实不展示。
	AnalysisMode     string `json:"analysis_mode,omitempty"`
	AIFallbackReason string `json:"ai_fallback_reason,omitempty"`
	StartedAt        *int64 `json:"started_at,omitempty"`
	FinishedAt       *int64 `json:"finished_at,omitempty"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
}

type FindingDTO struct {
	FindingID         string                `json:"finding_id"`
	RunID             string                `json:"run_id"`
	PolicyID          string                `json:"policy_id"`
	RiskLevel         string                `json:"risk_level"`
	Category          string                `json:"category"`
	Summary           string                `json:"summary"`
	Detail            string                `json:"detail,omitempty"`
	AffectedResources []AffectedResourceDTO `json:"affected_resources"`
	EvidenceRefs      []string              `json:"evidence_refs"`
	// EvidenceDetails 仅在单发现详情接口返回（包含曲线/统计/上下文），
	// 列表接口省略以控制响应体积。
	EvidenceDetails []EvidenceDetailDTO `json:"evidence_details,omitempty"`
	Recommendations []RecommendationDTO `json:"recommendations"`
	Confidence      float64             `json:"confidence"`
	Uncertainty     string              `json:"uncertainty"`
	CreatedAt       int64               `json:"created_at"`
}

// EvidenceDetailDTO 是发现证据快照的前端展示形态。
type EvidenceDetailDTO struct {
	EvidenceID      string              `json:"evidence_id"`
	Check           string              `json:"check,omitempty"`
	Type            string              `json:"type,omitempty"`
	Metric          string              `json:"metric,omitempty"`
	Unit            string              `json:"unit,omitempty"`
	Service         string              `json:"service,omitempty"`
	DimensionTarget string              `json:"dimension_target,omitempty"`
	Operator        string              `json:"operator,omitempty"`
	Threshold       float64             `json:"threshold,omitempty"`
	Stats           *metricstats.Stats  `json:"stats,omitempty"`
	Series          []metricstats.Point `json:"series,omitempty"`
	Context         string              `json:"context,omitempty"`
}

type RecommendationDTO struct {
	RecommendationID    string   `json:"recommendation_id"`
	FindingID           string   `json:"finding_id"`
	RunID               string   `json:"run_id"`
	Title               string   `json:"title"`
	Reason              string   `json:"reason"`
	SuggestedAction     string   `json:"suggested_action"`
	RiskLevel           string   `json:"risk_level"`
	Status              string   `json:"status"`
	CanCreateExecution  bool     `json:"can_create_execution"`
	Confidence          float64  `json:"confidence"`
	Uncertainty         string   `json:"uncertainty"`
	Steps               []string `json:"steps,omitempty"`
	Impact              string   `json:"impact,omitempty"`
	Verification        string   `json:"verification,omitempty"`
	Rollback            string   `json:"rollback,omitempty"`
	ExpectedEffect      string   `json:"expected_effect,omitempty"`
	TaskID              string   `json:"task_id,omitempty"`
	ExecutionStatus     string   `json:"execution_status,omitempty"`
	ExecutionFinishedAt *int64   `json:"execution_finished_at,omitempty"`
	RunbookTemplateID   string   `json:"runbook_template_id,omitempty"`
	KnowledgeDocumentID string   `json:"knowledge_document_id,omitempty"`
	EffectStatus        string   `json:"effect_status,omitempty"`
	EffectNote          string   `json:"effect_note,omitempty"`
	EffectVerifiedBy    string   `json:"effect_verified_by,omitempty"`
	EffectVerifiedAt    *int64   `json:"effect_verified_at,omitempty"`
	CreatedAt           int64    `json:"created_at"`
}

func toPolicyDTO(p *domain.InspectionPolicy) PolicyDTO {
	if p == nil {
		return PolicyDTO{}
	}
	return PolicyDTO{
		PolicyID: p.PolicyID, Name: p.Name, Enabled: p.Enabled, Schedule: p.Schedule,
		Scope: PolicyScopeDTO{
			Environment: p.Scope.Environment, AccountID: p.Scope.AccountID, Provider: p.Scope.Provider,
			ApplicationIDs: p.Scope.ApplicationIDs, ResourceTypes: p.Scope.ResourceTypes,
		},
		Checks: p.Checks, AgentProfile: p.AgentProfile, NotificationPolicyID: p.NotificationPolicyID,
		NotifyEnabled: p.NotifyEnabled, NotifyChannelID: p.NotifyChannelID, NotifyTemplateID: p.NotifyTemplateID,
		CreatedAt: p.CreatedAt.Unix(), UpdatedAt: p.UpdatedAt.Unix(),
	}
}

func toRunDTO(r *domain.InspectionRun) RunDTO {
	if r == nil {
		return RunDTO{}
	}
	dto := RunDTO{
		RunID: r.RunID, PolicyID: r.PolicyID, Status: string(r.Status),
		TriggerType: string(r.TriggerType), Summary: r.Summary,
		CreatedAt: r.CreatedAt.Unix(), UpdatedAt: r.UpdatedAt.Unix(),
	}
	for _, ev := range r.Timeline {
		dto.Timeline = append(dto.Timeline, TimelineEventDTO{TS: ev.TS, Event: ev.Event, Detail: ev.Detail})
		// 分析模式从 analysis_completed 事件派生（detail 形如
		// "mode=rule_fallback reason=model_invoke_failed"）——事件格式由
		// executeRun 单点产出，模块内一致；取最后一次出现以防重入。
		if ev.Event == "analysis_completed" {
			for _, field := range strings.Fields(ev.Detail) {
				if v, ok := strings.CutPrefix(field, "mode="); ok {
					dto.AnalysisMode = v
				}
				if v, ok := strings.CutPrefix(field, "reason="); ok {
					dto.AIFallbackReason = v
				}
			}
		}
	}
	if r.StartedAt != nil {
		ts := r.StartedAt.Unix()
		dto.StartedAt = &ts
	}
	if r.FinishedAt != nil {
		ts := r.FinishedAt.Unix()
		dto.FinishedAt = &ts
	}
	return dto
}

func tsPtr(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	v := t.Unix()
	return &v
}

func toFindingDTO(f *domain.InspectionFinding, recs []domain.Recommendation) FindingDTO {
	if f == nil {
		return FindingDTO{}
	}
	dto := FindingDTO{
		FindingID: f.FindingID, RunID: f.RunID, PolicyID: f.PolicyID,
		RiskLevel: string(f.RiskLevel), Category: f.Category, Summary: f.Summary, Detail: f.Detail,
		EvidenceRefs: f.EvidenceRefs, Confidence: f.Confidence, Uncertainty: f.Uncertainty,
		CreatedAt: f.CreatedAt.Unix(),
	}
	for _, ar := range f.AffectedResources {
		dto.AffectedResources = append(dto.AffectedResources, AffectedResourceDTO{Type: ar.Type, ID: ar.ID, Name: ar.Name})
	}
	for _, rec := range recs {
		dto.Recommendations = append(dto.Recommendations, toRecommendationDTO(&rec))
	}
	return dto
}

// toEvidenceDetailDTOs 将持久化证据快照映射为展示 DTO。
func toEvidenceDetailDTOs(items []domain.EvidenceDetail) []EvidenceDetailDTO {
	if len(items) == 0 {
		return nil
	}
	out := make([]EvidenceDetailDTO, 0, len(items))
	for _, item := range items {
		out = append(out, EvidenceDetailDTO{
			EvidenceID: item.EvidenceID, Check: item.Check, Type: item.Type,
			Metric: item.Metric, Unit: item.Unit, Service: item.Service,
			DimensionTarget: item.DimensionTarget, Operator: item.Operator,
			Threshold: item.Threshold, Stats: item.Stats, Series: item.Series,
			Context: item.Context,
		})
	}
	return out
}

// ToRecommendationDTO 将建议领域对象转为对外 DTO（HTTP 新接口复用）。
func ToRecommendationDTO(r *domain.Recommendation) RecommendationDTO {
	return toRecommendationDTO(r)
}

func toRecommendationDTO(r *domain.Recommendation) RecommendationDTO {
	if r == nil {
		return RecommendationDTO{}
	}
	dto := RecommendationDTO{
		RecommendationID: r.RecommendationID, FindingID: r.FindingID, RunID: r.RunID,
		Title: r.Title, Reason: r.Reason, SuggestedAction: r.SuggestedAction,
		RiskLevel: string(r.RiskLevel), Status: string(r.Status),
		CanCreateExecution: r.CanCreateExecution, Confidence: r.Confidence, Uncertainty: r.Uncertainty,
		Steps:  append([]string(nil), r.Solution.Steps...),
		Impact: r.Solution.Impact, Verification: r.Solution.Verification,
		Rollback: r.Solution.Rollback, ExpectedEffect: r.Solution.ExpectedEffect,
		TaskID: r.TaskID, ExecutionStatus: r.ExecutionStatus,
		RunbookTemplateID: r.RunbookTemplateID, KnowledgeDocumentID: r.KnowledgeDocumentID,
		EffectStatus: string(r.Effect.Status), EffectNote: r.Effect.Note,
		EffectVerifiedBy: r.Effect.VerifiedBy,
		CreatedAt:        r.CreatedAt.Unix(),
	}
	if r.ExecutionFinishedAt != nil {
		finished := r.ExecutionFinishedAt.Unix()
		dto.ExecutionFinishedAt = &finished
	}
	if r.Effect.VerifiedAt != nil {
		verified := r.Effect.VerifiedAt.Unix()
		dto.EffectVerifiedAt = &verified
	}
	return dto
}
