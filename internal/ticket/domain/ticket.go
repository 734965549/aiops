// Package domain 是 Ticket 上下文的领域层（批次 W2a）。
// 工单是告警处理/变更审批/问题跟进的统一协同载体（需求文档 §4.8）。
package domain

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound          = errors.New("ticket not found")
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrInvalidTransition = errors.New("invalid ticket status transition")
	ErrInvalidCategory   = errors.New("invalid ticket category")
	ErrInvalidPriority   = errors.New("invalid ticket priority")
	ErrInvalidObjectType = errors.New("invalid link object type")
)

// Status 工单状态机：open -> in_progress -> resolved -> closed；
// resolved 可驳回重开回 in_progress（处理不达标），closed 为终态不可变。
type Status string

const (
	StatusOpen       Status = "open"
	StatusInProgress Status = "in_progress"
	StatusResolved   Status = "resolved"
	StatusClosed     Status = "closed"
)

var validTransitions = map[Status][]Status{
	StatusOpen:       {StatusInProgress, StatusClosed},
	StatusInProgress: {StatusResolved, StatusOpen},
	StatusResolved:   {StatusInProgress, StatusClosed},
	StatusClosed:     {},
}

// CanTransition 状态机判定；同态转换不合法（必须显式动作驱动）。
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
	case StatusOpen, StatusInProgress, StatusResolved, StatusClosed:
		return true
	}
	return false
}

// IsTerminal closed 为终态：不再接受任何状态/内容变更。
func (s Status) IsTerminal() bool { return s == StatusClosed }

// Category 工单分类（需求 §4.8：工单分类）。
type Category string

const (
	CategoryGeneral  Category = "general"
	CategoryAlert    Category = "alert"
	CategoryChange   Category = "change"
	CategoryIncident Category = "incident"
	CategoryProblem  Category = "problem"
)

func (c Category) IsValid() bool {
	switch c {
	case CategoryGeneral, CategoryAlert, CategoryChange, CategoryIncident, CategoryProblem:
		return true
	}
	return false
}

// Priority 工单优先级。
type Priority string

const (
	PriorityLow      Priority = "low"
	PriorityMedium   Priority = "medium"
	PriorityHigh     Priority = "high"
	PriorityCritical Priority = "critical"
)

func (p Priority) IsValid() bool {
	switch p {
	case PriorityLow, PriorityMedium, PriorityHigh, PriorityCritical:
		return true
	}
	return false
}

// LinkObjectType 多态关联对象类型（需求 §4.8：关联告警、资源、变更、执行任务）。
type LinkObjectType string

const (
	LinkAlert     LinkObjectType = "alert"
	LinkResource  LinkObjectType = "resource"
	LinkExecution LinkObjectType = "execution"
	LinkChange    LinkObjectType = "change"
	LinkIncident  LinkObjectType = "incident"
)

func (t LinkObjectType) IsValid() bool {
	switch t {
	case LinkAlert, LinkResource, LinkExecution, LinkChange, LinkIncident:
		return true
	}
	return false
}

// ParticipantRole 参与角色：participant 参与人 / watcher 关注人。
type ParticipantRole string

const (
	RoleParticipant ParticipantRole = "participant"
	RoleWatcher     ParticipantRole = "watcher"
)

func (r ParticipantRole) IsValid() bool {
	return r == RoleParticipant || r == RoleWatcher
}

// Ticket 工单聚合根。
type Ticket struct {
	TicketID     string
	Title        string
	Description  string
	Category     Category
	Priority     Priority
	Status       Status
	CreatorID    string
	CreatorName  string
	AssigneeID   string
	AssigneeName string
	ResolvedAt   *time.Time
	ClosedAt     *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Validate 创建/更新不变量。
func (t *Ticket) Validate() error {
	if t == nil || t.Title == "" {
		return ErrInvalidArgument
	}
	if !t.Category.IsValid() {
		return ErrInvalidCategory
	}
	if !t.Priority.IsValid() {
		return ErrInvalidPriority
	}
	return nil
}

// Participant 参与人/关注人。
type Participant struct {
	TicketID    string          `json:"ticket_id"`
	UserID      string          `json:"user_id"`
	DisplayName string          `json:"display_name"`
	Role        ParticipantRole `json:"role"`
}

// Comment 评论（v1 不可变——创建后无编辑删除，保持审计可信）。
type Comment struct {
	CommentID  string    `json:"comment_id"`
	TicketID   string    `json:"ticket_id"`
	AuthorID   string    `json:"author_id"`
	AuthorName string    `json:"author_name"`
	Content    string    `json:"content"`
	CreatedAt  time.Time `json:"created_at"`
}

// Link 多态关联。
type Link struct {
	TicketID   string         `json:"ticket_id"`
	ObjectType LinkObjectType `json:"object_type"`
	ObjectID   string         `json:"object_id"`
	CreatedBy  string         `json:"created_by"`
	CreatedAt  time.Time      `json:"created_at"`
}

// Filter 列表查询过滤。
type Filter struct {
	Status     string
	Category   string
	Priority   string
	AssigneeID string
	CreatorID  string
	// Mine 语义：creator 或 assignee 或参与者命中（前端「我的工单」）。
	MineUserID string
	Keyword    string
	// ScopeUserID/ScopeOwnerTeams 数据范围过滤（批次 G1）：ScopeUserID 非空即启用。
	// 可见语义 = 无 alert 类型链接（无告警归属载体的协同对象全员可见，对齐批次 G3
	// 非告警来源执行同口径）OR 本人相关（creator/assignee/participant/watcher）
	// OR 任一 alert 链接的告警在 owner_team 派生链内；
	// ScopeOwnerTeams 为空时告警派生腿不成立（仅非 team 范围用户）。
	ScopeUserID     string
	ScopeOwnerTeams []string
	Page            int
	PageSize        int
}

// Repository 工单仓储端口。
type Repository interface {
	Create(ctx context.Context, t *Ticket) error
	Update(ctx context.Context, t *Ticket) error
	GetByID(ctx context.Context, ticketID string) (*Ticket, error)
	List(ctx context.Context, filter Filter) ([]Ticket, error)
	Count(ctx context.Context, filter Filter) (int64, error)
	// VisibleForUser 单工单数据范围判定（批次 G1 对象级收窄）：
	// 与列表过滤同一谓词——无 alert 链接全员可见，有 alert 链接需本人相关或派生链命中。
	VisibleForUser(ctx context.Context, ticketID, userID string, ownerTeams []string) (bool, error)
	AddParticipant(ctx context.Context, p *Participant) error
	RemoveParticipant(ctx context.Context, ticketID, userID string, role ParticipantRole) error
	ListParticipants(ctx context.Context, ticketID string) ([]Participant, error)
	AddComment(ctx context.Context, c *Comment) error
	ListComments(ctx context.Context, ticketID string) ([]Comment, error)
	AddLink(ctx context.Context, l *Link) error
	RemoveLink(ctx context.Context, ticketID string, objectType LinkObjectType, objectID string) error
	ListLinks(ctx context.Context, ticketID string) ([]Link, error)
	// 附件元数据（批次 X4；AttachmentRepository 方法并入主仓储端口——
	// 附件属工单聚合，同一事务边界语义）。
	CreateAttachment(ctx context.Context, a *Attachment) error
	GetAttachment(ctx context.Context, attachmentID string) (*Attachment, error)
	ListAttachments(ctx context.Context, ticketID string) ([]Attachment, error)
	DeleteAttachment(ctx context.Context, attachmentID string) error
}
