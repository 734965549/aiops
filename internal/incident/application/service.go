// Package application 是 Incident 上下文的用例编排层（批次 W3b/c）。
package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/incident/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
)

// Actor 操作者。
type Actor struct {
	UserID      string
	DisplayName string
}

// AuditRecorder 审计端口（best-effort）。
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

// AlertTimelineEntry 告警时间线条目（聚合视图端口——只读，不复制落库）。
type AlertTimelineEntry struct {
	AlertID   string
	EventType string
	Message   string
	CreatedAt time.Time
}

// AlertTimelineReader 关联告警时间线读取端口（asset/alert 适配器实现）。
type AlertTimelineReader interface {
	ListAlertEvents(ctx context.Context, alertID string) ([]AlertTimelineEntry, error)
}

// KnowledgeDraftCreator 知识库草稿创建端口（W3c 复盘沉淀；
// knowledge 适配器实现，返回草稿 document_id）。
type KnowledgeDraftCreator interface {
	CreateDraft(ctx context.Context, actor Actor, title, contentMD string, entities []KnowledgeEntity) (string, error)
}

// KnowledgeEntity 知识实体关联。
type KnowledgeEntity struct {
	Type string
	ID   string
}

// TimelineItem 聚合时间线统一条目（事件自身 + 关联告警合并视图）。
type TimelineItem struct {
	Source    string    `json:"source"` // incident / alert
	SourceID  string    `json:"source_id"`
	EventType string    `json:"event_type"`
	ActorName string    `json:"actor_name"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}

// IncidentInput 创建/更新输入。
type IncidentInput struct {
	Title       string
	Summary     string
	Severity    string
	ImpactScope string
	CommanderID string
}

// Service 事件用例服务。
type Service struct {
	repo      domain.Repository
	audit     AuditRecorder
	alerts    AlertTimelineReader
	knowledge KnowledgeDraftCreator
	now       func() time.Time
}

func NewService(repo domain.Repository) *Service {
	return &Service{repo: repo, now: time.Now}
}

func (s *Service) SetAuditRecorder(recorder AuditRecorder) { s.audit = recorder }

// SetAlertTimelineReader 注入告警时间线读取端口（可选；未注入时聚合视图只含事件自身）。
func (s *Service) SetAlertTimelineReader(reader AlertTimelineReader) { s.alerts = reader }

// SetKnowledgeDraftCreator 注入知识草稿端口（可选；未注入时沉淀入口返回 503）。
func (s *Service) SetKnowledgeDraftCreator(creator KnowledgeDraftCreator) { s.knowledge = creator }

func (s *Service) recordAudit(ctx context.Context, action, incidentID string, actor Actor, payload map[string]any) {
	if s.audit == nil {
		return
	}
	s.audit.Record(ctx, AuditEntry{Action: action, ResourceType: "incident", ResourceID: incidentID, Actor: actor, Payload: payload})
}

func (s *Service) addEvent(ctx context.Context, incidentID string, eventType domain.EventType, actor Actor, message string) {
	_ = s.repo.AddEvent(ctx, &domain.Event{
		EventID: uuid.NewString(), IncidentID: incidentID, EventType: eventType,
		ActorID: actor.UserID, ActorName: actor.DisplayName, Message: message,
		CreatedAt: s.now().UTC(),
	})
}

// Create 创建事件（手动或告警升格共用——升格由 EscalateAlert 包装）。
func (s *Service) Create(ctx context.Context, actor Actor, in IncidentInput) (*domain.Incident, error) {
	if s.repo == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "incident service is not enabled")
	}
	incident := &domain.Incident{
		IncidentID:  uuid.NewString(),
		Title:       strings.TrimSpace(in.Title),
		Summary:     strings.TrimSpace(in.Summary),
		Severity:    domain.Severity(strings.ToLower(strings.TrimSpace(in.Severity))),
		ImpactScope: strings.TrimSpace(in.ImpactScope),
		Status:      domain.StatusOpen,
		CommanderID: strings.TrimSpace(in.CommanderID),
		CreatorID:   actor.UserID,
		CreatorName: actor.DisplayName,
	}
	if incident.Severity == "" {
		incident.Severity = domain.SeverityP2
	}
	if err := incident.Validate(); err != nil {
		return nil, mapError(err)
	}
	if err := s.repo.Create(ctx, incident); err != nil {
		return nil, mapError(err)
	}
	s.addEvent(ctx, incident.IncidentID, domain.EventCreated, actor, "事件创建")
	s.recordAudit(ctx, "create", incident.IncidentID, actor, map[string]any{
		"title": incident.Title, "severity": string(incident.Severity),
	})
	return incident, nil
}

// EscalateAlert 告警升格事件：创建 category 语义的事件并自动关联告警；
// 标题/级别按告警事实预填（调用方传入告警快照，本服务不反向依赖 alert 模块）。
func (s *Service) EscalateAlert(ctx context.Context, actor Actor, alertID, alertName, alertSeverity string) (*domain.Incident, error) {
	alertID = strings.TrimSpace(alertID)
	if alertID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "alert_id is required")
	}
	incident, err := s.Create(ctx, actor, IncidentInput{
		Title:    "[告警升格] " + strings.TrimSpace(alertName),
		Severity: alertSeverity,
		Summary:  "由告警 " + alertID + " 升格",
	})
	if err != nil {
		return nil, mapError(err)
	}
	if err := s.AddLink(ctx, actor, incident.IncidentID, "alert", alertID); err != nil {
		return nil, mapError(err)
	}
	s.recordAudit(ctx, "escalate", incident.IncidentID, actor, map[string]any{"alert_id": alertID})
	return incident, nil
}

// Get 详情。
func (s *Service) Get(ctx context.Context, incidentID string) (*domain.Incident, error) {
	incident, err := s.repo.GetByID(ctx, strings.TrimSpace(incidentID))
	if err != nil {
		return nil, mapError(err)
	}
	return incident, nil
}

// List 分页列表。
func (s *Service) List(ctx context.Context, filter domain.Filter) ([]domain.Incident, int64, error) {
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

// Update 编辑基本信息；postmortem 终态拒绝变更。
func (s *Service) Update(ctx context.Context, actor Actor, incidentID string, in IncidentInput) (*domain.Incident, error) {
	incident, err := s.repo.GetByID(ctx, strings.TrimSpace(incidentID))
	if err != nil {
		return nil, mapError(err)
	}
	if incident.Status.IsTerminal() {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "postmortem incident is immutable")
	}
	if v := strings.TrimSpace(in.Title); v != "" {
		incident.Title = v
	}
	if in.Summary != "" {
		incident.Summary = strings.TrimSpace(in.Summary)
	}
	if v := strings.ToLower(strings.TrimSpace(in.Severity)); v != "" {
		incident.Severity = domain.Severity(v)
	}
	if in.ImpactScope != "" {
		incident.ImpactScope = strings.TrimSpace(in.ImpactScope)
	}
	if v := strings.TrimSpace(in.CommanderID); v != "" {
		incident.CommanderID = v
	}
	if err := incident.Validate(); err != nil {
		return nil, mapError(err)
	}
	if err := s.repo.Update(ctx, incident); err != nil {
		return nil, mapError(err)
	}
	s.recordAudit(ctx, "update", incident.IncidentID, actor, map[string]any{"title": incident.Title})
	return incident, nil
}

// Transition 状态流转 + 时间戳 + 时间线事件。
func (s *Service) Transition(ctx context.Context, actor Actor, incidentID, target string) (*domain.Incident, error) {
	incident, err := s.repo.GetByID(ctx, strings.TrimSpace(incidentID))
	if err != nil {
		return nil, mapError(err)
	}
	to := domain.Status(strings.ToLower(strings.TrimSpace(target)))
	if !to.IsValid() {
		return nil, apperr.New(apperr.CodeInvalidArgument, "unknown incident status")
	}
	// postmortem 状态只能经 PublishPostmortem 进入（结构化字段强制）。
	if to == domain.StatusPostmortem {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "use publish postmortem endpoint instead")
	}
	if !domain.CanTransition(incident.Status, to) {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "invalid incident status transition")
	}
	now := s.now().UTC()
	from := incident.Status
	switch to {
	case domain.StatusResolved:
		incident.ResolvedAt = &now
	case domain.StatusMitigating:
		incident.ResolvedAt = nil // 重开清除解决时间
	}
	incident.Status = to
	if err := s.repo.Update(ctx, incident); err != nil {
		return nil, mapError(err)
	}
	s.addEvent(ctx, incident.IncidentID, domain.EventTransition, actor, string(from)+" -> "+string(to))
	s.recordAudit(ctx, "transition", incident.IncidentID, actor, map[string]any{
		"from_status": string(from), "to_status": string(to),
	})
	return incident, nil
}

// RecordRootCause 根因记录；终态拒绝。
func (s *Service) RecordRootCause(ctx context.Context, actor Actor, incidentID, rootCause string) (*domain.Incident, error) {
	return s.recordTextField(ctx, actor, incidentID, rootCause, true)
}

// RecordResolution 处置过程记录；终态拒绝。
func (s *Service) RecordResolution(ctx context.Context, actor Actor, incidentID, resolution string) (*domain.Incident, error) {
	return s.recordTextField(ctx, actor, incidentID, resolution, false)
}

func (s *Service) recordTextField(ctx context.Context, actor Actor, incidentID, content string, isRootCause bool) (*domain.Incident, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "content is required")
	}
	incident, err := s.repo.GetByID(ctx, strings.TrimSpace(incidentID))
	if err != nil {
		return nil, mapError(err)
	}
	if incident.Status.IsTerminal() {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "postmortem incident is immutable")
	}
	eventType := domain.EventResolution
	action := "record_resolution"
	if isRootCause {
		incident.RootCause = content
		eventType = domain.EventRootCause
		action = "record_root_cause"
	} else {
		incident.ResolutionSummary = content
	}
	if err := s.repo.Update(ctx, incident); err != nil {
		return nil, mapError(err)
	}
	s.addEvent(ctx, incident.IncidentID, eventType, actor, "")
	s.recordAudit(ctx, action, incident.IncidentID, actor, nil)
	return incident, nil
}

// AddLink 关联对象（幂等）；类型白名单守卫。
func (s *Service) AddLink(ctx context.Context, actor Actor, incidentID, objectType, objectID string) error {
	incident, err := s.repo.GetByID(ctx, strings.TrimSpace(incidentID))
	if err != nil {
		return mapError(err)
	}
	if incident.Status.IsTerminal() {
		return apperr.New(apperr.CodeFailedPrecondition, "postmortem incident is immutable")
	}
	t := domain.LinkObjectType(strings.ToLower(strings.TrimSpace(objectType)))
	if !t.IsValid() {
		return apperr.New(apperr.CodeInvalidArgument, "object_type must be alert/change/execution/ticket/knowledge")
	}
	objectID = strings.TrimSpace(objectID)
	if objectID == "" {
		return apperr.New(apperr.CodeInvalidArgument, "object_id is required")
	}
	if err := s.repo.AddLink(ctx, &domain.Link{
		IncidentID: strings.TrimSpace(incidentID), ObjectType: t, ObjectID: objectID,
		CreatedBy: actor.UserID, CreatedAt: s.now().UTC(),
	}); err != nil {
		return mapError(err)
	}
	s.addEvent(ctx, strings.TrimSpace(incidentID), domain.EventLinkAdded, actor, string(t)+"/"+objectID)
	s.recordAudit(ctx, "add_link", strings.TrimSpace(incidentID), actor, map[string]any{"object_type": string(t), "object_id": objectID})
	return nil
}

// RemoveLink 解除关联。
func (s *Service) RemoveLink(ctx context.Context, actor Actor, incidentID, objectType, objectID string) error {
	t := domain.LinkObjectType(strings.ToLower(strings.TrimSpace(objectType)))
	if !t.IsValid() {
		return apperr.New(apperr.CodeInvalidArgument, "object_type must be alert/change/execution/ticket/knowledge")
	}
	incident, err := s.repo.GetByID(ctx, strings.TrimSpace(incidentID))
	if err != nil {
		return mapError(err)
	}
	if incident.Status.IsTerminal() {
		return apperr.New(apperr.CodeFailedPrecondition, "postmortem incident is immutable")
	}
	if err := s.repo.RemoveLink(ctx, strings.TrimSpace(incidentID), t, strings.TrimSpace(objectID)); err != nil {
		return mapError(err)
	}
	s.recordAudit(ctx, "remove_link", strings.TrimSpace(incidentID), actor, map[string]any{"object_type": string(t), "object_id": objectID})
	return nil
}

func (s *Service) Links(ctx context.Context, incidentID string) ([]domain.Link, error) {
	links, err := s.repo.ListLinks(ctx, strings.TrimSpace(incidentID))
	if err != nil {
		return nil, mapError(err)
	}
	return links, nil
}

