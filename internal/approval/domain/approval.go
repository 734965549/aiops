// Package domain 审批引擎领域层（批次 W4a）：审批单/审批步骤/状态机。
// 平台级共享能力——变更（W4）、高风险执行任务等需要人工审批的对象
// 统一经审批引擎流转，避免各模块各造一套审批语义。
package domain

import (
	"errors"
	"strings"
	"time"
)

var (
	ErrNotFound           = errors.New("approval not found")
	ErrInvalidTransition  = errors.New("invalid approval status transition")
	ErrAlreadyDecided     = errors.New("approval already decided")
	ErrInvalidObjectType  = errors.New("invalid approval object type")
	ErrNotCurrentApprover = errors.New("not the current step approver")
)

// Status 审批单状态机：
//
//	pending -> approved | rejected
//	pending -> cancelled（申请人撤回）
//
// approved/rejected/cancelled 均终态。
type Status string

const (
	StatusPending   Status = "pending"
	StatusApproved  Status = "approved"
	StatusRejected  Status = "rejected"
	StatusCancelled Status = "cancelled"
)

func (s Status) IsTerminal() bool {
	return s == StatusApproved || s == StatusRejected || s == StatusCancelled
}

func (s Status) IsValid() bool {
	switch s {
	case StatusPending, StatusApproved, StatusRejected, StatusCancelled:
		return true
	}
	return false
}

// ObjectType 审批对象类型（多态，与 incident link 同风格）。
type ObjectType string

const (
	ObjectChange    ObjectType = "change"
	ObjectExecution ObjectType = "execution"
	ObjectTicket    ObjectType = "ticket"
)

func (t ObjectType) IsValid() bool {
	switch t {
	case ObjectChange, ObjectExecution, ObjectTicket:
		return true
	}
	return false
}

// RiskLevel 审批风险等级（v1 决定审批链长度：critical 两级，其余单级）。
type RiskLevel string

const (
	RiskLow      RiskLevel = "low"
	RiskMedium   RiskLevel = "medium"
	RiskHigh     RiskLevel = "high"
	RiskCritical RiskLevel = "critical"
)

func (r RiskLevel) IsValid() bool {
	switch r {
	case RiskLow, RiskMedium, RiskHigh, RiskCritical:
		return true
	}
	return false
}

// RequiredSteps 审批链长度：critical 两级审批，其余单级（W5 可扩展按角色矩阵）。
func (r RiskLevel) RequiredSteps() int {
	if r == RiskCritical {
		return 2
	}
	return 1
}

// Request 审批单实体。
type Request struct {
	ApprovalID      string     `json:"approval_id"`
	ObjectType      ObjectType `json:"object_type"`
	ObjectID        string     `json:"object_id"`
	Title           string     `json:"title"`
	Reason          string     `json:"reason"`
	RiskLevel       RiskLevel  `json:"risk_level"`
	Status          Status     `json:"status"`
	CurrentStep     int        `json:"current_step"`
	ApplicantID     string     `json:"applicant_id"`
	ApplicantName   string     `json:"applicant_name"`
	DecidedBy       string     `json:"decided_by"`
	DecidedAt       *time.Time `json:"decided_at"`
	DecisionComment string     `json:"decision_comment"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	Steps           []Step     `json:"steps,omitempty"`
}

// Step 审批链步骤快照。
type Step struct {
	ApprovalID string     `json:"approval_id"`
	StepNo     int        `json:"step_no"`
	ApproverID string     `json:"approver_id"`
	Status     Status     `json:"status"`
	Comment    string     `json:"comment"`
	DecidedBy  string     `json:"decided_by"`
	DecidedAt  *time.Time `json:"decided_at"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

func (r *Request) Validate() error {
	if strings.TrimSpace(r.Title) == "" {
		return errors.New("approval title is required")
	}
	if !r.ObjectType.IsValid() {
		return ErrInvalidObjectType
	}
	if strings.TrimSpace(r.ObjectID) == "" {
		return errors.New("object_id is required")
	}
	if !r.RiskLevel.IsValid() {
		return errors.New("risk_level must be low/medium/high/critical")
	}
	return nil
}
