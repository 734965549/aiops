// Package persistence 是 Ticket 上下文的 GORM 持久化实现（批次 W2a/b）。
package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ticket/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ticketModel struct {
	ID           uint64     `gorm:"column:id;primaryKey"`
	TicketID     string     `gorm:"column:ticket_id"`
	Title        string     `gorm:"column:title"`
	Description  string     `gorm:"column:description"`
	Category     string     `gorm:"column:category"`
	Priority     string     `gorm:"column:priority"`
	Status       string     `gorm:"column:status"`
	CreatorID    string     `gorm:"column:creator_id"`
	CreatorName  string     `gorm:"column:creator_name"`
	AssigneeID   string     `gorm:"column:assignee_id"`
	AssigneeName string     `gorm:"column:assignee_name"`
	ResolvedAt   *time.Time `gorm:"column:resolved_at"`
	ClosedAt     *time.Time `gorm:"column:closed_at"`
	CreatedAt    time.Time  `gorm:"column:created_at"`
	UpdatedAt    time.Time  `gorm:"column:updated_at"`
}

func (ticketModel) TableName() string { return "ticket" }

type participantModel struct {
	ID          uint64    `gorm:"column:id;primaryKey"`
	TicketID    string    `gorm:"column:ticket_id"`
	UserID      string    `gorm:"column:user_id"`
	DisplayName string    `gorm:"column:display_name"`
	Role        string    `gorm:"column:role"`
	CreatedAt   time.Time `gorm:"column:created_at"`
	UpdatedAt   time.Time `gorm:"column:updated_at"`
}

func (participantModel) TableName() string { return "ticket_participant" }

type commentModel struct {
	ID         uint64    `gorm:"column:id;primaryKey"`
	CommentID  string    `gorm:"column:comment_id"`
	TicketID   string    `gorm:"column:ticket_id"`
	AuthorID   string    `gorm:"column:author_id"`
	AuthorName string    `gorm:"column:author_name"`
	Content    string    `gorm:"column:content"`
	CreatedAt  time.Time `gorm:"column:created_at"`
	UpdatedAt  time.Time `gorm:"column:updated_at"`
}

func (commentModel) TableName() string { return "ticket_comment" }

type linkModel struct {
	ID         uint64    `gorm:"column:id;primaryKey"`
	TicketID   string    `gorm:"column:ticket_id"`
	ObjectType string    `gorm:"column:object_type"`
	ObjectID   string    `gorm:"column:object_id"`
	CreatedBy  string    `gorm:"column:created_by"`
	CreatedAt  time.Time `gorm:"column:created_at"`
	UpdatedAt  time.Time `gorm:"column:updated_at"`
}

func (linkModel) TableName() string { return "ticket_link" }

// Repository GORM 实现。
type Repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func nowUTC() time.Time { return time.Now().UTC() }

func toModel(t *domain.Ticket) *ticketModel {
	return &ticketModel{
		TicketID: t.TicketID, Title: t.Title, Description: t.Description,
		Category: string(t.Category), Priority: string(t.Priority), Status: string(t.Status),
		CreatorID: t.CreatorID, CreatorName: t.CreatorName,
		AssigneeID: t.AssigneeID, AssigneeName: t.AssigneeName,
		ResolvedAt: t.ResolvedAt, ClosedAt: t.ClosedAt,
		CreatedAt: t.CreatedAt, UpdatedAt: nowUTC(),
	}
}

func toDomain(m *ticketModel) *domain.Ticket {
	return &domain.Ticket{
		TicketID: m.TicketID, Title: m.Title, Description: m.Description,
		Category: domain.Category(m.Category), Priority: domain.Priority(m.Priority),
		Status:    domain.Status(m.Status),
		CreatorID: m.CreatorID, CreatorName: m.CreatorName,
		AssigneeID: m.AssigneeID, AssigneeName: m.AssigneeName,
		ResolvedAt: m.ResolvedAt, ClosedAt: m.ClosedAt,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

func (r *Repository) Create(ctx context.Context, t *domain.Ticket) error {
	m := toModel(t)
	if m.CreatedAt.IsZero() {
		m.CreatedAt = nowUTC()
	}
	return r.db.WithContext(ctx).Create(m).Error
}

func (r *Repository) Update(ctx context.Context, t *domain.Ticket) error {
	m := toModel(t)
	// 全字段按业务 ID 条件更新——updated_at 由本层显式维护（项目约束）。
	return r.db.WithContext(ctx).Model(&ticketModel{}).
		Where("ticket_id = ?", t.TicketID).
		Updates(map[string]any{
			"title": m.Title, "description": m.Description, "category": m.Category,
			"priority": m.Priority, "status": m.Status,
			"assignee_id": m.AssigneeID, "assignee_name": m.AssigneeName,
			"resolved_at": m.ResolvedAt, "closed_at": m.ClosedAt, "updated_at": m.UpdatedAt,
		}).Error
}

func (r *Repository) GetByID(ctx context.Context, ticketID string) (*domain.Ticket, error) {
	var m ticketModel
	err := r.db.WithContext(ctx).Where("ticket_id = ?", ticketID).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return toDomain(&m), nil
}

func applyFilter(q *gorm.DB, filter domain.Filter) *gorm.DB {
	if v := strings.TrimSpace(filter.Status); v != "" {
		q = q.Where("status = ?", v)
	}
	if v := strings.TrimSpace(filter.Category); v != "" {
		q = q.Where("category = ?", v)
	}
	if v := strings.TrimSpace(filter.Priority); v != "" {
		q = q.Where("priority = ?", v)
	}
	if v := strings.TrimSpace(filter.AssigneeID); v != "" {
		q = q.Where("assignee_id = ?", v)
	}
	if v := strings.TrimSpace(filter.CreatorID); v != "" {
		q = q.Where("creator_id = ?", v)
	}
	if v := strings.TrimSpace(filter.MineUserID); v != "" {
		// 我的工单：创建/负责/参与任一命中。
		q = q.Where(
			"creator_id = ? OR assignee_id = ? OR ticket_id IN (SELECT ticket_id FROM ticket_participant WHERE user_id = ?)",
			v, v, v)
	}
	if v := strings.TrimSpace(filter.Keyword); v != "" {
		like := "%" + v + "%"
		q = q.Where("title ILIKE ? OR description ILIKE ?", like, like)
	}
	if v := strings.TrimSpace(filter.ScopeUserID); v != "" {
		q = applyTicketScopePredicate(q, v, filter.ScopeOwnerTeams)
	}
	return q
}

// applyTicketScopePredicate 数据范围谓词（批次 G1，列表/计数/对象级判定共用）：
// 可见 = 无 alert 类型链接（无告警归属载体的协同对象全员可见——对齐批次 G3
// 非告警来源执行同口径：跨人协作面不收窄）
//
//	OR 本人相关（creator/assignee/participant/watcher——协同关系腿，工单特有）
//	OR 任一 alert 链接的告警在 owner_team 派生链内。
//
// 告警派生链与 alert/execution 模块完全同构（labels.account_id 直连 + asset_resource 兜底）；
// ownerTeams 为空时告警派生腿不成立，只剩无链接腿与协同关系腿。
//
// 设计注记：为工单补充 alert 链接会把其可见性从"全员"收窄为"相关方+归属团队"——
// 这是有意的安全方向（链接后工单内容通常承载该告警的处置细节，不得经工单侧门泄露
// 告警范围外用户）；解除全部 alert 链接即恢复全员可见。
func applyTicketScopePredicate(q *gorm.DB, userID string, ownerTeams []string) *gorm.DB {
	noAlertLink := "NOT EXISTS (SELECT 1 FROM ticket_link tl_scope WHERE tl_scope.ticket_id = ticket.ticket_id AND tl_scope.object_type = 'alert')"
	selfLeg := "creator_id = ? OR assignee_id = ? OR ticket.ticket_id IN (SELECT ticket_id FROM ticket_participant WHERE user_id = ?)"
	if len(ownerTeams) == 0 {
		return q.Where(noAlertLink+" OR "+selfLeg, userID, userID, userID)
	}
	accountScope := "SELECT account_id FROM integration_account WHERE owner_team IN ?"
	alertScope := "SELECT alert_id FROM alert_alert WHERE labels->>'account_id' IN (" + accountScope + ") OR resource_id IN (SELECT resource_id FROM asset_resource WHERE integration_account_id IN (" + accountScope + "))"
	alertLeg := "ticket.ticket_id IN (SELECT ticket_id FROM ticket_link WHERE object_type = 'alert' AND object_id IN (" + alertScope + "))"
	return q.Where(
		noAlertLink+" OR "+selfLeg+" OR "+alertLeg,
		userID, userID, userID, ownerTeams, ownerTeams,
	)
}

// VisibleForUser 对象级判定：与列表过滤同一谓词。
func (r *Repository) VisibleForUser(ctx context.Context, ticketID, userID string, ownerTeams []string) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("ticket repository is not configured")
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return false, nil
	}
	var count int64
	q := r.db.WithContext(ctx).Model(&ticketModel{}).Where("ticket_id = ?", strings.TrimSpace(ticketID))
	q = applyTicketScopePredicate(q, userID, ownerTeams)
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *Repository) List(ctx context.Context, filter domain.Filter) ([]domain.Ticket, error) {
	var rows []ticketModel
	q := applyFilter(r.db.WithContext(ctx).Model(&ticketModel{}), filter).
		Order("created_at DESC")
	page, size := filter.Page, filter.PageSize
	if size <= 0 {
		size = 20
	}
	if page <= 0 {
		page = 1
	}
	q = q.Offset((page - 1) * size).Limit(size)
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Ticket, 0, len(rows))
	for i := range rows {
		out = append(out, *toDomain(&rows[i]))
	}
	return out, nil
}

func (r *Repository) Count(ctx context.Context, filter domain.Filter) (int64, error) {
	var total int64
	err := applyFilter(r.db.WithContext(ctx).Model(&ticketModel{}), filter).Count(&total).Error
	return total, err
}

func (r *Repository) AddParticipant(ctx context.Context, p *domain.Participant) error {
	m := participantModel{
		TicketID: p.TicketID, UserID: p.UserID, DisplayName: p.DisplayName,
		Role: string(p.Role), CreatedAt: nowUTC(), UpdatedAt: nowUTC(),
	}
	// 幂等：唯一索引 (ticket_id,user_id,role) 冲突忽略。
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "ticket_id"}, {Name: "user_id"}, {Name: "role"}}, DoNothing: true}).
		Create(&m).Error
}

func (r *Repository) RemoveParticipant(ctx context.Context, ticketID, userID string, role domain.ParticipantRole) error {
	return r.db.WithContext(ctx).
		Where("ticket_id = ? AND user_id = ? AND role = ?", ticketID, userID, string(role)).
		Delete(&participantModel{}).Error
}

func (r *Repository) ListParticipants(ctx context.Context, ticketID string) ([]domain.Participant, error) {
	var rows []participantModel
	if err := r.db.WithContext(ctx).Where("ticket_id = ?", ticketID).Order("created_at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Participant, 0, len(rows))
	for _, m := range rows {
		out = append(out, domain.Participant{
			TicketID: m.TicketID, UserID: m.UserID, DisplayName: m.DisplayName, Role: domain.ParticipantRole(m.Role),
		})
	}
	return out, nil
}

func (r *Repository) AddComment(ctx context.Context, c *domain.Comment) error {
	m := commentModel{
		CommentID: c.CommentID, TicketID: c.TicketID,
		AuthorID: c.AuthorID, AuthorName: c.AuthorName, Content: c.Content,
		CreatedAt: c.CreatedAt, UpdatedAt: nowUTC(),
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = nowUTC()
	}
	return r.db.WithContext(ctx).Create(&m).Error
}

func (r *Repository) ListComments(ctx context.Context, ticketID string) ([]domain.Comment, error) {
	var rows []commentModel
	if err := r.db.WithContext(ctx).Where("ticket_id = ?", ticketID).Order("created_at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Comment, 0, len(rows))
	for _, m := range rows {
		out = append(out, domain.Comment{
			CommentID: m.CommentID, TicketID: m.TicketID,
			AuthorID: m.AuthorID, AuthorName: m.AuthorName, Content: m.Content, CreatedAt: m.CreatedAt,
		})
	}
	return out, nil
}

func (r *Repository) AddLink(ctx context.Context, l *domain.Link) error {
	m := linkModel{
		TicketID: l.TicketID, ObjectType: string(l.ObjectType), ObjectID: l.ObjectID,
		CreatedBy: l.CreatedBy, CreatedAt: l.CreatedAt, UpdatedAt: nowUTC(),
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = nowUTC()
	}
	// 幂等：唯一索引 (ticket_id,object_type,object_id) 冲突忽略。
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "ticket_id"}, {Name: "object_type"}, {Name: "object_id"}}, DoNothing: true}).
		Create(&m).Error
}

func (r *Repository) RemoveLink(ctx context.Context, ticketID string, objectType domain.LinkObjectType, objectID string) error {
	res := r.db.WithContext(ctx).
		Where("ticket_id = ? AND object_type = ? AND object_id = ?", ticketID, string(objectType), objectID).
		Delete(&linkModel{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return apperr.New(apperr.CodeNotFound, "ticket link not found")
	}
	return nil
}

func (r *Repository) ListLinks(ctx context.Context, ticketID string) ([]domain.Link, error) {
	var rows []linkModel
	if err := r.db.WithContext(ctx).Where("ticket_id = ?", ticketID).Order("created_at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Link, 0, len(rows))
	for _, m := range rows {
		out = append(out, domain.Link{
			TicketID: m.TicketID, ObjectType: domain.LinkObjectType(m.ObjectType),
			ObjectID: m.ObjectID, CreatedBy: m.CreatedBy, CreatedAt: m.CreatedAt,
		})
	}
	return out, nil
}

var _ domain.Repository = (*Repository)(nil)
