// Package domain 变更与发布管理领域层（批次 W4b）：变更单实体/状态机/领域错误。
package domain

import (
	"errors"
	"strings"
	"time"
)

var (
	ErrNotFound          = errors.New("change not found")
	ErrInvalidTransition = errors.New("invalid change status transition")
	ErrInvalidType       = errors.New("invalid change type")
	ErrInvalidRisk       = errors.New("invalid change risk level")
)

// Status 变更状态机：
//
//	draft -> pending_approval -> approved -> scheduled -> releasing -> verifying -> done
//	                                          |            |            |
//	                                          v            v            v
//	                                       cancelled    rolled_back  rolled_back
//	pending_approval -> draft（审批拒绝/撤回打回）
//	done / rolled_back / cancelled 均终态。
type Status string

const (
	StatusDraft           Status = "draft"
	StatusPendingApproval Status = "pending_approval"
	StatusApproved        Status = "approved"
	StatusScheduled       Status = "scheduled"
	StatusReleasing       Status = "releasing"
	StatusVerifying       Status = "verifying"
	StatusDone            Status = "done"
	StatusRolledBack      Status = "rolled_back"
	StatusCancelled       Status = "cancelled"
)

func (s Status) IsValid() bool {
	switch s {
	case StatusDraft, StatusPendingApproval, StatusApproved, StatusScheduled,
		StatusReleasing, StatusVerifying, StatusDone, StatusRolledBack, StatusCancelled:
		return true
	}
	return false
}

func (s Status) IsTerminal() bool {
	return s == StatusDone || s == StatusRolledBack || s == StatusCancelled
}

// CanTransition 合法流转表。approved->cancelled 允许（发布前取消）；
// releasing/verifying 不可直接 cancel——必须先回滚（安全语义：进行中的变更不能凭空消失）。
func CanTransition(from, to Status) bool {
	switch from {
	case StatusDraft:
		return to == StatusPendingApproval || to == StatusCancelled
	case StatusPendingApproval:
		return to == StatusApproved || to == StatusDraft
	case StatusApproved:
		return to == StatusScheduled || to == StatusCancelled
	case StatusScheduled:
		return to == StatusReleasing || to == StatusCancelled
	case StatusReleasing:
		return to == StatusVerifying || to == StatusRolledBack
	case StatusVerifying:
		return to == StatusDone || to == StatusRolledBack
	}
	return false
}

// Type 变更类型。
type Type string

const (
	TypeNormal    Type = "normal"    // 常规变更（需审批）
	TypeStandard  Type = "standard"  // 标准变更（预授权低风险，仍需审批留痕）
	TypeEmergency Type = "emergency" // 紧急变更（审批链不变，语义标记优先处理）
)

func (t Type) IsValid() bool {
	switch t {
	case TypeNormal, TypeStandard, TypeEmergency:
		return true
	}
	return false
}

// Change 变更单实体。
type Change struct {
	ChangeID        string     `json:"change_id"`
	Title           string     `json:"title"`
	Description     string     `json:"description"`
	ChangeType      Type       `json:"change_type"`
	RiskLevel       string     `json:"risk_level"`
	Status          Status     `json:"status"`
	ApplicationID   string     `json:"application_id"`
	ApplicationName string     `json:"application_name"`
	// BusinessLine/Environment/Cluster 是全局维度快照字段（adr-global-context-switcher 决策 1.2）：
	// 创建/更新时从关联应用拷贝，snapshot 语义——应用后续改维度不回溯历史变更单；
	// 无关联应用可解析时为哨兵值 'unknown'，不伪造真实归属。
	BusinessLine string     `json:"business_line"`
	Environment  string     `json:"environment"`
	Cluster      string     `json:"cluster"`
	ResourceIDs  string     `json:"resource_ids"` // 逗号分隔业务 ID 列表（v1 简建模）
	Version         string     `json:"version"`
	OwnerID         string     `json:"owner_id"`
	OwnerName       string     `json:"owner_name"`
	ApprovalID      string     `json:"approval_id"` // 关联审批单（approval engine）
	ScheduledAt     *time.Time `json:"scheduled_at"`
	ReleasePlan     string     `json:"release_plan"`   // 发布计划（Markdown/结构化文本）
	RollbackPlan    string     `json:"rollback_plan"`  // 回滚方案
	VerifyChecklist string     `json:"verify_checklist"` // 发布后验证清单
	ChangeReport    string     `json:"change_report"`  // 变更报告（done/rolled_back 时生成）
	AIRiskAnalysis  string     `json:"ai_risk_analysis"`
	AIRiskAnalyzedAt *time.Time `json:"ai_risk_analyzed_at"`
	FinishedAt      *time.Time `json:"finished_at"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

func (c *Change) Validate() error {
	if strings.TrimSpace(c.Title) == "" {
		return errors.New("change title is required")
	}
	if !c.ChangeType.IsValid() {
		return ErrInvalidType
	}
	switch c.RiskLevel {
	case "low", "medium", "high", "critical":
	default:
		return ErrInvalidRisk
	}
	return nil
}

// Event 变更事件（自身时间线）。
type Event struct {
	ChangeID  string    `json:"change_id"`
	EventType string    `json:"event_type"`
	ActorID   string    `json:"actor_id"`
	ActorName string    `json:"actor_name"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}

const (
	EventCreated          = "created"
	EventUpdated          = "updated"
	EventSubmitApproval   = "submit_approval"
	EventApproved         = "approved"
	EventApprovalRejected = "approval_rejected"
	EventApprovalCanceled = "approval_canceled"
	EventScheduled        = "scheduled"
	EventReleaseStarted   = "release_started"
	EventVerifyStarted    = "verify_started"
	EventDone             = "done"
	EventRolledBack       = "rolled_back"
	EventCancelled        = "cancelled"
)

// StepStatus 发布步骤状态：pending -> active -> done（或 skipped）。
type StepStatus string

const (
	StepPending StepStatus = "pending"
	StepActive  StepStatus = "active"
	StepDone    StepStatus = "done"
	StepSkipped StepStatus = "skipped"
)

// ReleaseStep 发布步骤（分批 + 暂停点建模；v1 不臆造 CI/CD 集成）。
// pause_before=true 表示该步骤不会自动激活，需人工 resume（灰度观察语义）。
// runbook_template_id 非空时激活步骤自动生成 Execution 任务（强制 pending_confirm 由风险等级保证）。
type ReleaseStep struct {
	ChangeID          string     `json:"change_id"`
	StepNo            int        `json:"step_no"`
	Name              string     `json:"name"`
	BatchLabel        string     `json:"batch_label"`
	PauseBefore       bool       `json:"pause_before"`
	Status            StepStatus `json:"status"`
	RunbookTemplateID string     `json:"runbook_template_id"`
	TargetType        string     `json:"target_type"`
	TargetID          string     `json:"target_id"`
	TargetName        string     `json:"target_name"`
	ExecTaskID        string     `json:"exec_task_id"`
	CompletedAt       *time.Time `json:"completed_at"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

const (
	EventStepDefined   = "step_defined"
	EventStepActivated = "step_activated"
	EventStepCompleted = "step_completed"
	EventStepResumed   = "step_resumed"
	EventRiskAnalyzed  = "risk_analyzed"
)
