// Package persistence 是 Incident 上下文的 GORM 持久化实现（批次 W3a/b）。
package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/incident/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type incidentModel struct {
	ID                    uint64     `gorm:"column:id;primaryKey"`
	IncidentID            string     `gorm:"column:incident_id"`
	Title                 string     `gorm:"column:title"`
	Summary               string     `gorm:"column:summary"`
	Severity              string     `gorm:"column:severity"`
	ImpactScope           string     `gorm:"column:impact_scope"`
	Status                string     `gorm:"column:status"`
	CommanderID           string     `gorm:"column:commander_id"`
	CommanderName         string     `gorm:"column:commander_name"`
	RootCause             string     `gorm:"column:root_cause"`
	ResolutionSummary     string     `gorm:"column:resolution_summary"`
	PostmortemConclusion  string     `gorm:"column:postmortem_conclusion"`
	PostmortemActionItems string     `gorm:"column:postmortem_action_items"`
	PostmortemAt          *time.Time `gorm:"column:postmortem_at"`
	ResolvedAt            *time.Time `gorm:"column:resolved_at"`
	CreatorID             string     `gorm:"column:creator_id"`
	CreatorName           string     `gorm:"column:creator_name"`
	CreatedAt             time.Time  `gorm:"column:created_at"`
	UpdatedAt             time.Time  `gorm:"column:updated_at"`
}

func (incidentModel) TableName() string { return "incident" }

type linkModel struct {
	ID         uint64    `gorm:"column:id;primaryKey"`
	IncidentID string    `gorm:"column:incident_id"`
	ObjectType string    `gorm:"column:object_type"`
	ObjectID   string    `gorm:"column:object_id"`
	CreatedBy  string    `gorm:"column:created_by"`
	CreatedAt  time.Time `gorm:"column:created_at"`
	UpdatedAt  time.Time `gorm:"column:updated_at"`
}

func (linkModel) TableName() string { return "incident_link" }

type eventModel struct {
	ID         uint64    `gorm:"column:id;primaryKey"`
	EventID    string    `gorm:"column:event_id"`
	IncidentID string    `gorm:"column:incident_id"`
	EventType  string    `gorm:"column:event_type"`
	ActorID    string    `gorm:"column:actor_id"`
	ActorName  string    `gorm:"column:actor_name"`
	Message    string    `gorm:"column:message"`
	CreatedAt  time.Time `gorm:"column:created_at"`
	UpdatedAt  time.Time `gorm:"column:updated_at"`
}

func (eventModel) TableName() string { return "incident_event" }

// Repository GORM 实现。
type Repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func nowUTC() time.Time { return time.Now().UTC() }

func toModel(i *domain.Incident) *incidentModel {
	return &incidentModel{
		IncidentID: i.IncidentID, Title: i.Title, Summary: i.Summary,
		Severity: string(i.Severity), ImpactScope: i.ImpactScope, Status: string(i.Status),
		CommanderID: i.CommanderID, CommanderName: i.CommanderName,
		RootCause: i.RootCause, ResolutionSummary: i.ResolutionSummary,
		PostmortemConclusion: i.PostmortemConclusion, PostmortemActionItems: i.PostmortemActionItems,
		PostmortemAt: i.PostmortemAt, ResolvedAt: i.ResolvedAt,
		CreatorID: i.CreatorID, CreatorName: i.CreatorName,
		CreatedAt: i.CreatedAt, UpdatedAt: nowUTC(),
	}
}

func toDomain(m *incidentModel) *domain.Incident {
	return &domain.Incident{
		IncidentID: m.IncidentID, Title: m.Title, Summary: m.Summary,
		Severity: domain.Severity(m.Severity), ImpactScope: m.ImpactScope, Status: domain.Status(m.Status),
		CommanderID: m.CommanderID, CommanderName: m.CommanderName,
		RootCause: m.RootCause, ResolutionSummary: m.ResolutionSummary,
		PostmortemConclusion: m.PostmortemConclusion, PostmortemActionItems: m.PostmortemActionItems,
		PostmortemAt: m.PostmortemAt, ResolvedAt: m.ResolvedAt,
		CreatorID: m.CreatorID, CreatorName: m.CreatorName,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

func (r *Repository) Create(ctx context.Context, i *domain.Incident) error {
	m := toModel(i)
	if m.CreatedAt.IsZero() {
		m.CreatedAt = nowUTC()
	}
	return r.db.WithContext(ctx).Create(m).Error
}

func (r *Repository) Update(ctx context.Context, i *domain.Incident) error {
	m := toModel(i)
	return r.db.WithContext(ctx).Model(&incidentModel{}).
		Where("incident_id = ?", i.IncidentID).
		Updates(map[string]any{
			"title": m.Title, "summary": m.Summary, "severity": m.Severity,
			"impact_scope": m.ImpactScope, "status": m.Status,
			"commander_id": m.CommanderID, "commander_name": m.CommanderName,
			"root_cause": m.RootCause, "resolution_summary": m.ResolutionSummary,
			"postmortem_conclusion": m.PostmortemConclusion, "postmortem_action_items": m.PostmortemActionItems,
			"postmortem_at": m.PostmortemAt, "resolved_at": m.ResolvedAt, "updated_at": m.UpdatedAt,
		}).Error
}

func (r *Repository) GetByID(ctx context.Context, incidentID string) (*domain.Incident, error) {
	var m incidentModel
	err := r.db.WithContext(ctx).Where("incident_id = ?", incidentID).First(&m).Error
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
	if v := strings.TrimSpace(filter.Severity); v != "" {
		q = q.Where("severity = ?", v)
	}
	if v := strings.TrimSpace(filter.Keyword); v != "" {
		like := "%" + v + "%"
		q = q.Where("title ILIKE ? OR summary ILIKE ?", like, like)
	}
	return q
}

func (r *Repository) List(ctx context.Context, filter domain.Filter) ([]domain.Incident, error) {
	var rows []incidentModel
	q := applyFilter(r.db.WithContext(ctx).Model(&incidentModel{}), filter).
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
	out := make([]domain.Incident, 0, len(rows))
	for i := range rows {
		out = append(out, *toDomain(&rows[i]))
	}
	return out, nil
}

func (r *Repository) Count(ctx context.Context, filter domain.Filter) (int64, error) {
	var total int64
	err := applyFilter(r.db.WithContext(ctx).Model(&incidentModel{}), filter).Count(&total).Error
	return total, err
}

func (r *Repository) AddLink(ctx context.Context, l *domain.Link) error {
	m := linkModel{
		IncidentID: l.IncidentID, ObjectType: string(l.ObjectType), ObjectID: l.ObjectID,
		CreatedBy: l.CreatedBy, CreatedAt: l.CreatedAt, UpdatedAt: nowUTC(),
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = nowUTC()
	}
	// 幂等：唯一索引 (incident_id,object_type,object_id) 冲突忽略。
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "incident_id"}, {Name: "object_type"}, {Name: "object_id"}}, DoNothing: true}).
		Create(&m).Error
}

func (r *Repository) RemoveLink(ctx context.Context, incidentID string, objectType domain.LinkObjectType, objectID string) error {
	res := r.db.WithContext(ctx).
		Where("incident_id = ? AND object_type = ? AND object_id = ?", incidentID, string(objectType), objectID).
		Delete(&linkModel{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *Repository) ListLinks(ctx context.Context, incidentID string) ([]domain.Link, error) {
	var rows []linkModel
	if err := r.db.WithContext(ctx).Where("incident_id = ?", incidentID).Order("created_at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Link, 0, len(rows))
	for _, m := range rows {
		out = append(out, domain.Link{
			IncidentID: m.IncidentID, ObjectType: domain.LinkObjectType(m.ObjectType),
			ObjectID: m.ObjectID, CreatedBy: m.CreatedBy, CreatedAt: m.CreatedAt,
		})
	}
	return out, nil
}

func (r *Repository) AddEvent(ctx context.Context, e *domain.Event) error {
	m := eventModel{
		EventID: e.EventID, IncidentID: e.IncidentID, EventType: string(e.EventType),
		ActorID: e.ActorID, ActorName: e.ActorName, Message: e.Message,
		CreatedAt: e.CreatedAt, UpdatedAt: nowUTC(),
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = nowUTC()
	}
	return r.db.WithContext(ctx).Create(&m).Error
}

func (r *Repository) ListEvents(ctx context.Context, incidentID string) ([]domain.Event, error) {
	var rows []eventModel
	if err := r.db.WithContext(ctx).Where("incident_id = ?", incidentID).Order("created_at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Event, 0, len(rows))
	for _, m := range rows {
		out = append(out, domain.Event{
			EventID: m.EventID, IncidentID: m.IncidentID, EventType: domain.EventType(m.EventType),
			ActorID: m.ActorID, ActorName: m.ActorName, Message: m.Message, CreatedAt: m.CreatedAt,
		})
	}
	return out, nil
}

var _ domain.Repository = (*Repository)(nil)
