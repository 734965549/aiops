// Package domain 是 Incident 上下文的领域层（批次 W3a）。
// 事件是告警升格后的处置协同载体：影响面评估、处置过程、根因与复盘沉淀
//（信息架构 §4.3.4）。
package domain

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound          = errors.New("incident not found")
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrInvalidTransition = errors.New("invalid incident status transition")
	ErrInvalidSeverity   = errors.New("invalid incident severity")
	ErrInvalidObjectType = errors.New("invalid link object type")
)

// Status 事件状态机：open -> mitigating -> resolved -> postmortem；
// mitigating 可退回 open（降级误判）；resolved 可重开回 mitigating（复发）；
// postmortem 是复盘完成终态（内容不可变，与知识沉淀快照一致性要求对齐）。
type Status string

const (
	StatusOpen       Status = "open"
	StatusMitigating Status = "mitigating"
	StatusResolved   Status = "resolved"
	StatusPostmortem Status = "postmortem"
)

var validTransitions = map[Status][]Status{
	StatusOpen:       {StatusMitigating},
	StatusMitigating: {StatusResolved, StatusOpen},
	StatusResolved:   {StatusMitigating, StatusPostmortem},
	StatusPostmortem: {},
}

// CanTransition 状态机判定；同态转换不合法。
func CanTransition(from, to Status) bool {
	for _, next := range validTransitions[from] {
		if next == to {
			return true
		}
	}
	return false
}

func (s Status) IsValid() bool {
	switch s {
	case StatusOpen, StatusMitigating, StatusResolved, StatusPostmortem:
		return true
	}
	return false
}

// IsTerminal postmortem 为终态：复盘完成后事件档案冻结。
func (s Status) IsTerminal() bool { return s == StatusPostmortem }

// Severity 事件级别：对齐平台告警级别枚举（p0/p1/p2/p3/info）。
type Severity string

const (
	SeverityP0   Severity = "p0"
	SeverityP1   Severity = "p1"
	SeverityP2   Severity = "p2"
	SeverityP3   Severity = "p3"
	SeverityInfo Severity = "info"
)

func (s Severity) IsValid() bool {
	switch s {
	case SeverityP0, SeverityP1, SeverityP2, SeverityP3, SeverityInfo:
		return true
	}
	return false
}

// LinkObjectType 多态关联对象类型（告警/变更/执行/工单——复盘时还原处置链路）。
type LinkObjectType string

const (
	LinkAlert     LinkObjectType = "alert"
	LinkChange    LinkObjectType = "change"
	LinkExecution LinkObjectType = "execution"
	LinkTicket    LinkObjectType = "ticket"
	LinkKnowledge LinkObjectType = "knowledge"
)

func (t LinkObjectType) IsValid() bool {
	switch t {
	case LinkAlert, LinkChange, LinkExecution, LinkTicket, LinkKnowledge:
		return true
	}
	return false
}

// Incident 事件聚合根。
type Incident struct {
	IncidentID           string
	Title                string
	Summary              string
	Severity             Severity
	ImpactScope          string
	Status               Status
	CommanderID          string
	CommanderName        string
	RootCause            string
	ResolutionSummary    string
	PostmortemConclusion string
	PostmortemActionItems string
	PostmortemAt         *time.Time
	ResolvedAt           *time.Time
	CreatorID            string
	CreatorName          string
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// Validate 创建/更新不变量。
func (i *Incident) Validate() error {
	if i == nil || i.Title == "" {
		return ErrInvalidArgument
	}
	if !i.Severity.IsValid() {
		return ErrInvalidSeverity
	}
	return nil
}

// Link 多态关联。
type Link struct {
	IncidentID string         `json:"incident_id"`
	ObjectType LinkObjectType `json:"object_type"`
	ObjectID   string         `json:"object_id"`
	CreatedBy  string         `json:"created_by"`
	CreatedAt  time.Time      `json:"created_at"`
}

// EventType 事件时间线事件类型。
type EventType string

const (
	EventCreated         EventType = "created"
	EventTransition      EventType = "transition"
	EventRootCause       EventType = "root_cause_updated"
	EventResolution      EventType = "resolution_updated"
	EventPostmortem      EventType = "postmortem_published"
	EventLinkAdded       EventType = "link_added"
	EventKnowledgeDraft  EventType = "knowledge_draft_created"
)

// Event 事件自身时间线（关联对象时间线在读取时聚合，不落库——
// 避免双写不一致，契约如实登记）。
type Event struct {
	EventID   string    `json:"event_id"`
	IncidentID string   `json:"incident_id"`
	EventType EventType `json:"event_type"`
	ActorID   string    `json:"actor_id"`
	ActorName string    `json:"actor_name"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}

// Filter 列表查询过滤。
type Filter struct {
	Status   string
	Severity string
	Keyword  string
	Page     int
	PageSize int
}

// Repository 事件仓储端口。
type Repository interface {
	Create(ctx context.Context, i *Incident) error
	Update(ctx context.Context, i *Incident) error
	GetByID(ctx context.Context, incidentID string) (*Incident, error)
	List(ctx context.Context, filter Filter) ([]Incident, error)
	Count(ctx context.Context, filter Filter) (int64, error)
	AddLink(ctx context.Context, l *Link) error
	RemoveLink(ctx context.Context, incidentID string, objectType LinkObjectType, objectID string) error
	ListLinks(ctx context.Context, incidentID string) ([]Link, error)
	AddEvent(ctx context.Context, e *Event) error
	ListEvents(ctx context.Context, incidentID string) ([]Event, error)
}
