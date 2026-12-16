// Package application 审批引擎用例编排（批次 W4a）。
//
// 关键设计：审批通过与业务对象状态推进解耦——引擎只产出 approved/rejected
// 终态与审计，对象方（变更/执行）通过 DecisionListener 端口订阅终态事件
// 完成自身状态机推进（模块化单体内进程内直连，拆服务时换消息）。
package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/approval/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
)

// Actor 操作者。
type Actor struct {
	UserID      string
	DisplayName string
}

// Repository 审批持久化端口。
type Repository interface {
	Create(ctx context.Context, req *domain.Request, steps []domain.Step) error
	Update(ctx context.Context, req *domain.Request) error
	UpdateStep(ctx context.Context, step *domain.Step) error
	GetByID(ctx context.Context, approvalID string) (*domain.Request, error)
	List(ctx context.Context, filter Filter) ([]domain.Request, error)
	Count(ctx context.Context, filter Filter) (int64, error)
	ListSteps(ctx context.Context, approvalID string) ([]domain.Step, error)
	HasPendingForObject(ctx context.Context, objectType domain.ObjectType, objectID string) (bool, error)
}

// Filter 列表过滤。
type Filter struct {
	Status      string
	ObjectType  string
	ObjectID    string
	ApplicantID string
	ApproverID  string // 待我审批：当前步骤审批人匹配且步骤 pending
	Keyword     string
	Offset      int
	Limit       int
}

// AuditEntry 审计端口。
type AuditEntry struct {
	Action   string
	ObjectID string
	Actor    Actor
	Payload  map[string]any
}

// AuditRecorder 审计记录端口。
type AuditRecorder interface {
	Record(ctx context.Context, entry AuditEntry)
}

// DecisionListener 审批终态订阅端口（变更/执行等对象方实现）。
type DecisionListener interface {
	OnApprovalDecided(ctx context.Context, req *domain.Request) error
}

type Service struct {
	repo      Repository
	audit     AuditRecorder
	listeners []DecisionListener
	now       func() time.Time
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo, now: time.Now}
}

func (s *Service) SetAuditRecorder(recorder AuditRecorder) { s.audit = recorder }

// RegisterListener 注册终态订阅者（装配层注入，进程内同步调用；
// listener 失败不阻塞审批主流程——业务对象侧需有补偿查询能力）。
func (s *Service) RegisterListener(listener DecisionListener) {
	s.listeners = append(s.listeners, listener)
}

// SubmitInput 提交审批输入。
type SubmitInput struct {
	ObjectType string
	ObjectID   string
	Title      string
	Reason     string
	RiskLevel  string
	// ApproverIDs 各级审批人（v1：单级一人 / critical 两级，按顺序）；
	// 为空表示开放审批（任何持 app:approvals:approve 权限者可审批）。
	ApproverIDs []string
}

// Submit 提交审批：幂等守卫（同对象已有 pending 审批时拒绝重复提交）。
func (s *Service) Submit(ctx context.Context, actor Actor, in SubmitInput) (*domain.Request, error) {
	risk := domain.RiskLevel(strings.ToLower(strings.TrimSpace(in.RiskLevel)))
	if risk == "" {
		risk = domain.RiskMedium
	}
	req := &domain.Request{
		ApprovalID:    "appr-" + uuid.NewString()[:8],
		ObjectType:    domain.ObjectType(strings.ToLower(strings.TrimSpace(in.ObjectType))),
		ObjectID:      strings.TrimSpace(in.ObjectID),
		Title:         strings.TrimSpace(in.Title),
		Reason:        strings.TrimSpace(in.Reason),
		RiskLevel:     risk,
		Status:        domain.StatusPending,
		CurrentStep:   1,
		ApplicantID:   actor.UserID,
		ApplicantName: actor.DisplayName,
		CreatedAt:     s.now().UTC(),
		UpdatedAt:     s.now().UTC(),
	}
	if err := req.Validate(); err != nil {
		return nil, apperr.Wrap(err, apperr.CodeInvalidArgument, "invalid approval request")
	}
	pending, err := s.repo.HasPendingForObject(ctx, req.ObjectType, req.ObjectID)
	if err != nil {
		return nil, mapError(err)
	}
	if pending {
		return nil, apperr.New(apperr.CodeAlreadyExists, "object already has a pending approval")
	}
	steps := buildSteps(req, in.ApproverIDs, s.now().UTC())
	if err := s.repo.Create(ctx, req, steps); err != nil {
		return nil, mapError(err)
	}
	s.recordAudit(ctx, "submit", req.ApprovalID, actor, map[string]any{
		"object_type": string(req.ObjectType), "object_id": req.ObjectID, "risk_level": string(req.RiskLevel),
	})
	out, err := s.repo.GetByID(ctx, req.ApprovalID)
	if err != nil {
		return nil, mapError(err)
	}
	return s.attachSteps(ctx, out)
}

func buildSteps(req *domain.Request, approverIDs []string, now time.Time) []domain.Step {
	required := req.RiskLevel.RequiredSteps()
	steps := make([]domain.Step, 0, required)
	for i := 1; i <= required; i++ {
		approver := ""
		if i <= len(approverIDs) {
			approver = strings.TrimSpace(approverIDs[i-1])
		}
		steps = append(steps, domain.Step{
			ApprovalID: req.ApprovalID,
			StepNo:     i,
			ApproverID: approver,
			Status:     domain.StatusPending,
			CreatedAt:  now,
			UpdatedAt:  now,
		})
	}
	return steps
}

// Decide 审批决定（approve/reject）：必须当前步骤审批人；逐级推进；
// 全部通过则审批单 approved，任一级拒绝则 rejected 终态。
func (s *Service) Decide(ctx context.Context, actor Actor, approvalID string, approve bool, comment string) (*domain.Request, error) {
	req, err := s.repo.GetByID(ctx, strings.TrimSpace(approvalID))
	if err != nil {
		return nil, mapError(err)
	}
	if req.Status.IsTerminal() {
		return nil, apperr.Wrap(domain.ErrAlreadyDecided, apperr.CodeFailedPrecondition, "approval already decided")
	}
	steps, err := s.repo.ListSteps(ctx, req.ApprovalID)
	if err != nil {
		return nil, mapError(err)
	}
	var current *domain.Step
	for i := range steps {
		if steps[i].StepNo == req.CurrentStep {
			current = &steps[i]
			break
		}
	}
	if current == nil {
		return nil, apperr.New(apperr.CodeInternal, "approval current step missing")
	}
	// 审批人校验：步骤指定了审批人时必须本人；未指定（开放审批）由权限码把关即可。
	if current.ApproverID != "" && current.ApproverID != actor.UserID {
		return nil, apperr.Wrap(domain.ErrNotCurrentApprover, apperr.CodePermissionDenied, "not the current step approver")
	}
	// 四眼守卫（批次 L5c，execution 对象专属）：申请人本人不得审批任何步骤——
	// 无此守卫时开放审批下创建人可自批自建，审批门禁形同虚设（ops/approval-contract.md §1）。
	// 对象特化而非全域推广：change/ticket 既有行为不变（登记复评项）。
	if req.ObjectType == domain.ObjectExecution && strings.TrimSpace(actor.UserID) == strings.TrimSpace(req.ApplicantID) {
		return nil, apperr.Wrap(domain.ErrNotCurrentApprover, apperr.CodePermissionDenied, "applicant cannot approve own execution task (four-eyes)")
	}
	now := s.now().UTC()
	current.DecidedBy = actor.UserID
	current.DecidedAt = &now
	current.Comment = strings.TrimSpace(comment)
	if approve {
		current.Status = domain.StatusApproved
	} else {
		current.Status = domain.StatusRejected
	}
	current.UpdatedAt = now
	if err := s.repo.UpdateStep(ctx, current); err != nil {
		return nil, mapError(err)
	}

	decided := false
	if !approve {
		req.Status = domain.StatusRejected
		decided = true
	} else if req.CurrentStep >= len(steps) {
		req.Status = domain.StatusApproved
		decided = true
	} else {
		req.CurrentStep++
	}
	if decided {
		req.DecidedBy = actor.UserID
		req.DecidedAt = &now
		req.DecisionComment = strings.TrimSpace(comment)
	}
	req.UpdatedAt = now
	if err := s.repo.Update(ctx, req); err != nil {
		return nil, mapError(err)
	}
	s.recordAudit(ctx, decideAction(approve), req.ApprovalID, actor, map[string]any{
		"step_no": current.StepNo, "final": decided,
	})
	if decided {
		s.notifyListeners(ctx, req)
	}
	return s.attachSteps(ctx, req)
}

func decideAction(approve bool) string {
	if approve {
		return "approve"
	}
	return "reject"
}

// notifyListeners 同步通知终态订阅者；单个失败不阻塞（对象方可补偿查询）。
func (s *Service) notifyListeners(ctx context.Context, req *domain.Request) {
	for _, l := range s.listeners {
		_ = l.OnApprovalDecided(ctx, req)
	}
}

// Cancel 申请人撤回（仅 pending）。
func (s *Service) Cancel(ctx context.Context, actor Actor, approvalID string) (*domain.Request, error) {
	req, err := s.repo.GetByID(ctx, strings.TrimSpace(approvalID))
	if err != nil {
		return nil, mapError(err)
	}
	if req.Status.IsTerminal() {
		return nil, apperr.Wrap(domain.ErrAlreadyDecided, apperr.CodeFailedPrecondition, "approval already decided")
	}
	if req.ApplicantID != actor.UserID {
		return nil, apperr.New(apperr.CodePermissionDenied, "only applicant can cancel")
	}
	now := s.now().UTC()
	req.Status = domain.StatusCancelled
	req.UpdatedAt = now
	if err := s.repo.Update(ctx, req); err != nil {
		return nil, mapError(err)
	}
	s.recordAudit(ctx, "cancel", req.ApprovalID, actor, nil)
	s.notifyListeners(ctx, req)
	return s.attachSteps(ctx, req)
}

func (s *Service) Get(ctx context.Context, approvalID string) (*domain.Request, error) {
	req, err := s.repo.GetByID(ctx, strings.TrimSpace(approvalID))
	if err != nil {
		return nil, mapError(err)
	}
	return s.attachSteps(ctx, req)
}

func (s *Service) List(ctx context.Context, filter Filter) ([]domain.Request, int64, error) {
	items, err := s.repo.List(ctx, filter)
	if err != nil {
		return nil, 0, mapError(err)
	}
	total, err := s.repo.Count(ctx, filter)
	if err != nil {
		return nil, 0, mapError(err)
	}
	return items, total, nil
}

func (s *Service) attachSteps(ctx context.Context, req *domain.Request) (*domain.Request, error) {
	steps, err := s.repo.ListSteps(ctx, req.ApprovalID)
	if err != nil {
		return nil, mapError(err)
	}
	req.Steps = steps
	return req, nil
}

func (s *Service) recordAudit(ctx context.Context, action, objectID string, actor Actor, payload map[string]any) {
	if s.audit == nil {
		return
	}
	s.audit.Record(ctx, AuditEntry{Action: action, ObjectID: objectID, Actor: actor, Payload: payload})
}
