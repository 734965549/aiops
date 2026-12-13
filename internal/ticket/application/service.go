// Package application 是 Ticket 上下文的用例编排层（批次 W2b）。
package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ticket/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
)

// Actor 操作者（经装配层从请求上下文注入）。
type Actor struct {
	UserID      string
	DisplayName string
}

// AuditRecorder 审计端口（与既有模块同构——best-effort 写入）。
type AuditRecorder interface {
	Record(ctx context.Context, entry AuditEntry)
}

// AuditEntry 审计条目。
type AuditEntry struct {
	Action       string
	ResourceType string
	ResourceID   string
	Actor        Actor
	Payload      map[string]any
}

// TicketInput 创建/更新输入。
type TicketInput struct {
	Title       string
	Description string
	Category    string
	Priority    string
	AssigneeID  string
}

// Service 工单用例服务。
type Service struct {
	repo  domain.Repository
	audit AuditRecorder
	now   func() time.Time
	// 批次 X2：事件通知端口与通道绑定（可选注入，见 notification_port.go）。
	notifier         NotificationSender
	notifyChannelID  string
	notifyTemplateID string
	// 批次 X4：附件存储端口与单附件大小上限（可选注入，见 attachment.go）。
	attachmentStorage  domain.AttachmentStorage
	attachmentMaxBytes int64
	// 批次 G1：数据范围解析端口（可选注入，见 service_scope.go）。
	ownerTeamScope OwnerTeamScopeResolver
}

func NewService(repo domain.Repository) *Service {
	return &Service{repo: repo, now: time.Now}
}

// SetAuditRecorder 注入审计端口（可选；未注入时跳过审计不阻断用例）。
func (s *Service) SetAuditRecorder(recorder AuditRecorder) {
	s.audit = recorder
}

func (s *Service) recordAudit(ctx context.Context, action string, ticketID string, actor Actor, payload map[string]any) {
	if s.audit == nil {
		return
	}
	s.audit.Record(ctx, AuditEntry{
		Action: action, ResourceType: "ticket", ResourceID: ticketID, Actor: actor, Payload: payload,
	})
}

// Create 创建工单：创建者自动成为 participant。
func (s *Service) Create(ctx context.Context, actor Actor, in TicketInput) (*domain.Ticket, error) {
	if s.repo == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "ticket service is not enabled")
	}
	ticket := &domain.Ticket{
		TicketID:    uuid.NewString(),
		Title:       strings.TrimSpace(in.Title),
		Description: strings.TrimSpace(in.Description),
		Category:    domain.Category(strings.ToLower(strings.TrimSpace(in.Category))),
		Priority:    domain.Priority(strings.ToLower(strings.TrimSpace(in.Priority))),
		Status:      domain.StatusOpen,
		CreatorID:   actor.UserID,
		CreatorName: actor.DisplayName,
	}
	if ticket.Category == "" {
		ticket.Category = domain.CategoryGeneral
	}
	if ticket.Priority == "" {
		ticket.Priority = domain.PriorityMedium
	}
	if err := ticket.Validate(); err != nil {
		return nil, mapError(err)
	}
	if assignee := strings.TrimSpace(in.AssigneeID); assignee != "" {
		ticket.AssigneeID = assignee
	}
	if err := s.repo.Create(ctx, ticket); err != nil {
		return nil, mapError(err)
	}
	_ = s.repo.AddParticipant(ctx, &domain.Participant{
		TicketID: ticket.TicketID, UserID: actor.UserID, DisplayName: actor.DisplayName, Role: domain.RoleParticipant,
	})
	s.recordAudit(ctx, "create", ticket.TicketID, actor, map[string]any{
		"title": ticket.Title, "category": string(ticket.Category), "priority": string(ticket.Priority),
	})
	s.notifyCreated(ctx, ticket, actor)
	return ticket, nil
}

// Get 详情（含参与人/评论/关联由 handler 分别组装）。
// 批次 G1：对象级数据范围判定——存在性先行（404 先于 403）。
func (s *Service) Get(ctx context.Context, ticketID, actorUserID string) (*domain.Ticket, error) {
	ticketID = strings.TrimSpace(ticketID)
	ticket, err := s.repo.GetByID(ctx, ticketID)
	if err != nil {
		return nil, mapError(err)
	}
	if err := s.checkScope(ctx, ticketID, actorUserID); err != nil {
		return nil, err
	}
	return ticket, nil
}

// List 分页列表。批次 G1：操作者数据范围注入过滤（无端口/无操作者保持接入前行为）。
func (s *Service) List(ctx context.Context, filter domain.Filter, actorUserID string) ([]domain.Ticket, int64, error) {
	if err := s.applyScopeToFilter(ctx, actorUserID, &filter); err != nil {
		return nil, 0, err
	}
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

// Update 编辑标题/描述/分类/优先级；closed 终态拒绝变更。
func (s *Service) Update(ctx context.Context, actor Actor, ticketID string, in TicketInput) (*domain.Ticket, error) {
	ticket, err := s.repo.GetByID(ctx, strings.TrimSpace(ticketID))
	if err != nil {
		return nil, mapError(err)
	}
	if err := s.checkScope(ctx, ticketID, actor.UserID); err != nil {
		return nil, err
	}
	if ticket.Status.IsTerminal() {
		return nil, apperr.Wrap(domain.ErrInvalidTransition, apperr.CodeFailedPrecondition, "closed ticket is immutable")
	}
	if title := strings.TrimSpace(in.Title); title != "" {
		ticket.Title = title
	}
	if in.Description != "" {
		ticket.Description = strings.TrimSpace(in.Description)
	}
	if category := strings.ToLower(strings.TrimSpace(in.Category)); category != "" {
		ticket.Category = domain.Category(category)
	}
	if priority := strings.ToLower(strings.TrimSpace(in.Priority)); priority != "" {
		ticket.Priority = domain.Priority(priority)
	}
	if err := ticket.Validate(); err != nil {
		return nil, mapError(err)
	}
	if err := s.repo.Update(ctx, ticket); err != nil {
		return nil, mapError(err)
	}
	s.recordAudit(ctx, "update", ticket.TicketID, actor, map[string]any{"title": ticket.Title})
	return ticket, nil
}

// Transition 状态流转：状态机守卫 + resolved/closed 时间戳；closed 终态不可动。
func (s *Service) Transition(ctx context.Context, actor Actor, ticketID string, target string) (*domain.Ticket, error) {
	ticket, err := s.repo.GetByID(ctx, strings.TrimSpace(ticketID))
	if err != nil {
		return nil, mapError(err)
	}
	if err := s.checkScope(ctx, ticketID, actor.UserID); err != nil {
		return nil, err
	}
	to := domain.Status(strings.ToLower(strings.TrimSpace(target)))
	if !to.IsValid() {
		return nil, apperr.New(apperr.CodeInvalidArgument, "unknown ticket status")
	}
	if !domain.CanTransition(ticket.Status, to) {
		return nil, apperr.Wrap(domain.ErrInvalidTransition, apperr.CodeFailedPrecondition, "invalid ticket status transition")
	}
	// from 必须在变更前捕获——批次 X2 修复：此前审计载荷在 ticket.Status=to
	// 之后读取 from_status，导致 from/to 恒相等（审计事实失真）。
	from := ticket.Status
	now := s.now().UTC()
	switch to {
	case domain.StatusResolved:
		ticket.ResolvedAt = &now
	case domain.StatusClosed:
		ticket.ClosedAt = &now
	case domain.StatusInProgress, domain.StatusOpen:
		// 重开清除解决时间——状态如实反映未解决。
		ticket.ResolvedAt = nil
	}
	ticket.Status = to
	if err := s.repo.Update(ctx, ticket); err != nil {
		return nil, mapError(err)
	}
	s.recordAudit(ctx, "transition", ticket.TicketID, actor, map[string]any{"from_status": string(from), "to_status": string(to)})
	s.notifyTransitioned(ctx, ticket, actor, from)
	return ticket, nil
}

// Assign 负责人指派（assign 权限动作）；负责人自动成为 participant。
func (s *Service) Assign(ctx context.Context, actor Actor, ticketID string, assigneeID, assigneeName string) (*domain.Ticket, error) {
	ticket, err := s.repo.GetByID(ctx, strings.TrimSpace(ticketID))
	if err != nil {
		return nil, mapError(err)
	}
	if err := s.checkScope(ctx, ticketID, actor.UserID); err != nil {
		return nil, err
	}
	if ticket.Status.IsTerminal() {
		return nil, apperr.Wrap(domain.ErrInvalidTransition, apperr.CodeFailedPrecondition, "closed ticket is immutable")
	}
	assigneeID = strings.TrimSpace(assigneeID)
	if assigneeID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "assignee_id is required")
	}
	ticket.AssigneeID = assigneeID
	ticket.AssigneeName = strings.TrimSpace(assigneeName)
	if err := s.repo.Update(ctx, ticket); err != nil {
		return nil, mapError(err)
	}
	// 幂等：唯一索引 (ticket_id,user_id,role) 冲突即已存在。
	_ = s.repo.AddParticipant(ctx, &domain.Participant{
		TicketID: ticket.TicketID, UserID: assigneeID, DisplayName: ticket.AssigneeName, Role: domain.RoleParticipant,
	})
	s.recordAudit(ctx, "assign", ticket.TicketID, actor, map[string]any{"assignee_id": assigneeID})
	s.notifyAssigned(ctx, ticket, actor)
	return ticket, nil
}

// AddComment 评论；closed 工单仍可评论（事后复盘记录不属状态变更）。
func (s *Service) AddComment(ctx context.Context, actor Actor, ticketID, content string) (*domain.Comment, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "comment content is required")
	}
	ticket, err := s.repo.GetByID(ctx, strings.TrimSpace(ticketID))
	if err != nil {
		return nil, mapError(err)
	}
	if err := s.checkScope(ctx, ticketID, actor.UserID); err != nil {
		return nil, err
	}
	comment := &domain.Comment{
		CommentID: uuid.NewString(), TicketID: ticket.TicketID,
		AuthorID: actor.UserID, AuthorName: actor.DisplayName,
		Content: content, CreatedAt: s.now().UTC(),
	}
	if err := s.repo.AddComment(ctx, comment); err != nil {
		return nil, mapError(err)
	}
	s.recordAudit(ctx, "comment", ticket.TicketID, actor, map[string]any{"comment_id": comment.CommentID})
	return comment, nil
}

// AddParticipant 添加参与人/关注人（幂等——唯一索引去重）。
func (s *Service) AddParticipant(ctx context.Context, actor Actor, ticketID, userID, displayName, role string) error {
	if _, err := s.repo.GetByID(ctx, strings.TrimSpace(ticketID)); err != nil {
		return mapError(err)
	}
	if err := s.checkScope(ctx, ticketID, actor.UserID); err != nil {
		return err
	}
	r := domain.ParticipantRole(strings.ToLower(strings.TrimSpace(role)))
	if !r.IsValid() {
		return apperr.New(apperr.CodeInvalidArgument, "role must be participant or watcher")
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return apperr.New(apperr.CodeInvalidArgument, "user_id is required")
	}
	if err := s.repo.AddParticipant(ctx, &domain.Participant{
		TicketID: strings.TrimSpace(ticketID), UserID: userID, DisplayName: strings.TrimSpace(displayName), Role: r,
	}); err != nil {
		return mapError(err)
	}
	s.recordAudit(ctx, "add_participant", strings.TrimSpace(ticketID), actor, map[string]any{"user_id": userID, "role": string(r)})
	return nil
}

// RemoveParticipant 移除参与人/关注人。
func (s *Service) RemoveParticipant(ctx context.Context, actor Actor, ticketID, userID, role string) error {
	r := domain.ParticipantRole(strings.ToLower(strings.TrimSpace(role)))
	if !r.IsValid() {
		return apperr.New(apperr.CodeInvalidArgument, "role must be participant or watcher")
	}
	// 批次 G1：补存在性装载 + 对象级数据范围判定（404 先于 403）。
	if _, err := s.repo.GetByID(ctx, strings.TrimSpace(ticketID)); err != nil {
		return mapError(err)
	}
	if err := s.checkScope(ctx, ticketID, actor.UserID); err != nil {
		return err
	}
	if err := s.repo.RemoveParticipant(ctx, strings.TrimSpace(ticketID), strings.TrimSpace(userID), r); err != nil {
		return mapError(err)
	}
	s.recordAudit(ctx, "remove_participant", strings.TrimSpace(ticketID), actor, map[string]any{"user_id": userID, "role": string(r)})
	return nil
}

// AddLink 关联对象（幂等——唯一索引去重）；类型白名单守卫。
func (s *Service) AddLink(ctx context.Context, actor Actor, ticketID, objectType, objectID string) error {
	if _, err := s.repo.GetByID(ctx, strings.TrimSpace(ticketID)); err != nil {
		return mapError(err)
	}
	if err := s.checkScope(ctx, ticketID, actor.UserID); err != nil {
		return err
	}
	t := domain.LinkObjectType(strings.ToLower(strings.TrimSpace(objectType)))
	if !t.IsValid() {
		return apperr.Wrap(domain.ErrInvalidObjectType, apperr.CodeInvalidArgument, "object_type must be alert/resource/execution/change/incident")
	}
	objectID = strings.TrimSpace(objectID)
	if objectID == "" {
		return apperr.New(apperr.CodeInvalidArgument, "object_id is required")
	}
	if err := s.repo.AddLink(ctx, &domain.Link{
		TicketID: strings.TrimSpace(ticketID), ObjectType: t, ObjectID: objectID,
		CreatedBy: actor.UserID, CreatedAt: s.now().UTC(),
	}); err != nil {
		return mapError(err)
	}
	s.recordAudit(ctx, "add_link", strings.TrimSpace(ticketID), actor, map[string]any{"object_type": string(t), "object_id": objectID})
	return nil
}

// RemoveLink 解除关联。
func (s *Service) RemoveLink(ctx context.Context, actor Actor, ticketID, objectType, objectID string) error {
	t := domain.LinkObjectType(strings.ToLower(strings.TrimSpace(objectType)))
	if !t.IsValid() {
		return apperr.Wrap(domain.ErrInvalidObjectType, apperr.CodeInvalidArgument, "object_type must be alert/resource/execution/change/incident")
	}
	// 批次 G1：补存在性装载 + 对象级数据范围判定（404 先于 403）。
	if _, err := s.repo.GetByID(ctx, strings.TrimSpace(ticketID)); err != nil {
		return mapError(err)
	}
	if err := s.checkScope(ctx, ticketID, actor.UserID); err != nil {
		return err
	}
	if err := s.repo.RemoveLink(ctx, strings.TrimSpace(ticketID), t, strings.TrimSpace(objectID)); err != nil {
		return mapError(err)
	}
	s.recordAudit(ctx, "remove_link", strings.TrimSpace(ticketID), actor, map[string]any{"object_type": string(t), "object_id": objectID})
	return nil
}

func (s *Service) Participants(ctx context.Context, ticketID string) ([]domain.Participant, error) {
	return s.repo.ListParticipants(ctx, strings.TrimSpace(ticketID))
}

func (s *Service) Comments(ctx context.Context, ticketID string) ([]domain.Comment, error) {
	return s.repo.ListComments(ctx, strings.TrimSpace(ticketID))
}

func (s *Service) Links(ctx context.Context, ticketID string) ([]domain.Link, error) {
	return s.repo.ListLinks(ctx, strings.TrimSpace(ticketID))
}
