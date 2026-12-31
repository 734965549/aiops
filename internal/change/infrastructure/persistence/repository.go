// Package persistence 变更上下文 GORM 持久化实现（批次 W4b）。
package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/change/application"
	"github.com/734965549/aiops/internal/change/domain"
	"gorm.io/gorm"
)

type changeModel struct {
	ID               uint64     `gorm:"column:id;primaryKey"`
	ChangeID         string     `gorm:"column:change_id"`
	Title            string     `gorm:"column:title"`
	Description      string     `gorm:"column:description"`
	ChangeType       string     `gorm:"column:change_type"`
	RiskLevel        string     `gorm:"column:risk_level"`
	Status           string     `gorm:"column:status"`
	ApplicationID    string     `gorm:"column:application_id"`
	ApplicationName  string     `gorm:"column:application_name"`
	BusinessLine     string     `gorm:"column:business_line"`
	Environment      string     `gorm:"column:environment"`
	Cluster          string     `gorm:"column:cluster"`
	ResourceIDs      string     `gorm:"column:resource_ids"`
	Version          string     `gorm:"column:version"`
	OwnerID          string     `gorm:"column:owner_id"`
	OwnerName        string     `gorm:"column:owner_name"`
	ApprovalID       string     `gorm:"column:approval_id"`
	ScheduledAt      *time.Time `gorm:"column:scheduled_at"`
	ReleasePlan      string     `gorm:"column:release_plan"`
	RollbackPlan     string     `gorm:"column:rollback_plan"`
	VerifyChecklist  string     `gorm:"column:verify_checklist"`
	ChangeReport     string     `gorm:"column:change_report"`
	AIRiskAnalysis   string     `gorm:"column:ai_risk_analysis"`
	AIRiskAnalyzedAt *time.Time `gorm:"column:ai_risk_analyzed_at"`
	FinishedAt       *time.Time `gorm:"column:finished_at"`
	CreatedAt        time.Time  `gorm:"column:created_at"`
	UpdatedAt        time.Time  `gorm:"column:updated_at"`
}

func (changeModel) TableName() string { return "change_request" }

type eventModel struct {
	ID        uint64    `gorm:"column:id;primaryKey"`
	ChangeID  string    `gorm:"column:change_id"`
	EventType string    `gorm:"column:event_type"`
	ActorID   string    `gorm:"column:actor_id"`
	ActorName string    `gorm:"column:actor_name"`
	Message   string    `gorm:"column:message"`
	CreatedAt time.Time `gorm:"column:created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at"`
}

func (eventModel) TableName() string { return "change_event" }

type Repository struct {
	db *gorm.DB
}

func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Create(ctx context.Context, c *domain.Change) error {
	return r.db.WithContext(ctx).Create(toModel(c)).Error
}

func (r *Repository) Update(ctx context.Context, c *domain.Change) error {
	res := r.db.WithContext(ctx).Model(&changeModel{}).
		Where("change_id = ?", c.ChangeID).
		Updates(map[string]any{
			"title": c.Title, "description": c.Description,
			"change_type": string(c.ChangeType), "risk_level": c.RiskLevel, "status": string(c.Status),
			"application_id": c.ApplicationID, "application_name": c.ApplicationName,
			"business_line": c.BusinessLine, "environment": c.Environment, "cluster": c.Cluster,
			"resource_ids": c.ResourceIDs, "version": c.Version,
			"owner_id": c.OwnerID, "owner_name": c.OwnerName, "approval_id": c.ApprovalID,
			"scheduled_at": c.ScheduledAt, "release_plan": c.ReleasePlan,
			"rollback_plan": c.RollbackPlan, "verify_checklist": c.VerifyChecklist,
			"change_report": c.ChangeReport, "ai_risk_analysis": c.AIRiskAnalysis,
			"ai_risk_analyzed_at": c.AIRiskAnalyzedAt, "finished_at": c.FinishedAt, "updated_at": c.UpdatedAt,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *Repository) GetByID(ctx context.Context, changeID string) (*domain.Change, error) {
	var m changeModel
	err := r.db.WithContext(ctx).Where("change_id = ?", changeID).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return toDomain(&m), nil
}

func (r *Repository) List(ctx context.Context, filter application.Filter) ([]domain.Change, error) {
	var models []changeModel
	q := r.applyFilter(r.db.WithContext(ctx), filter)
	err := q.Order("id DESC").Offset(filter.Offset).Limit(filter.Limit).Find(&models).Error
	if err != nil {
		return nil, err
	}
	out := make([]domain.Change, 0, len(models))
	for i := range models {
		out = append(out, *toDomain(&models[i]))
	}
	return out, nil
}

func (r *Repository) Count(ctx context.Context, filter application.Filter) (int64, error) {
	var total int64
	q := r.applyFilter(r.db.WithContext(ctx).Model(&changeModel{}), filter)
	err := q.Count(&total).Error
	return total, err
}

func (r *Repository) applyFilter(q *gorm.DB, filter application.Filter) *gorm.DB {
	if v := strings.TrimSpace(filter.Status); v != "" {
		q = q.Where("status = ?", v)
	}
	if v := strings.TrimSpace(filter.ChangeType); v != "" {
		q = q.Where("change_type = ?", v)
	}
	if v := strings.TrimSpace(filter.RiskLevel); v != "" {
		q = q.Where("risk_level = ?", v)
	}
	if v := strings.TrimSpace(filter.ApplicationID); v != "" {
		q = q.Where("application_id = ?", v)
	}
	if v := strings.TrimSpace(filter.ResourceID); v != "" {
		// resource_ids 为逗号分隔业务 ID 列表；string_to_array token 等值匹配避免子串误命中。
		q = q.Where("? = ANY(string_to_array(REPLACE(resource_ids, ' ', ''), ','))", v)
	}
	if v := strings.TrimSpace(filter.OwnerID); v != "" {
		q = q.Where("owner_id = ?", v)
	}
	if v := strings.TrimSpace(filter.Keyword); v != "" {
		q = q.Where("title ILIKE ? OR description ILIKE ?", "%"+v+"%", "%"+v+"%")
	}
	if v := strings.TrimSpace(filter.BusinessLine); v != "" {
		q = q.Where("business_line = ?", v)
	}
	if v := strings.TrimSpace(filter.Environment); v != "" {
		q = q.Where("environment = ?", v)
	}
	if v := strings.TrimSpace(filter.Cluster); v != "" {
		q = q.Where("cluster = ?", v)
	}
	// 活动重叠窗口（批次 J5b）：created_at/scheduled_at/finished_at 任一落入窗口即命中。
	// NULL 列在 SQL 比较中自然排除；仅一端为零值时按开区间处理。
	if !filter.ActiveFrom.IsZero() || !filter.ActiveTo.IsZero() {
		var conds []string
		var args []any
		for _, col := range []string{"created_at", "scheduled_at", "finished_at"} {
			switch {
			case !filter.ActiveFrom.IsZero() && !filter.ActiveTo.IsZero():
				conds = append(conds, "("+col+" BETWEEN ? AND ?)")
				args = append(args, filter.ActiveFrom, filter.ActiveTo)
			case !filter.ActiveFrom.IsZero():
				conds = append(conds, "("+col+" >= ?)")
				args = append(args, filter.ActiveFrom)
			default:
				conds = append(conds, "("+col+" <= ?)")
				args = append(args, filter.ActiveTo)
			}
		}
		// 外层括号必须显式：GORM 多个 Where 以 AND 连接但不自动包裹单个表达式，
		// 不加括号会让 OR 组逃出 status/keyword 等并列条件（与 asset 仓储 keyword 过滤同一约定）。
		q = q.Where("("+strings.Join(conds, " OR ")+")", args...)
	}
	return q
}

func (r *Repository) AddEvent(ctx context.Context, e *domain.Event) error {
	m := &eventModel{
		ChangeID: e.ChangeID, EventType: e.EventType,
		ActorID: e.ActorID, ActorName: e.ActorName,
		Message: e.Message, CreatedAt: e.CreatedAt, UpdatedAt: e.CreatedAt,
	}
	return r.db.WithContext(ctx).Create(m).Error
}

func (r *Repository) ListEvents(ctx context.Context, changeID string) ([]domain.Event, error) {
	var models []eventModel
	err := r.db.WithContext(ctx).Where("change_id = ?", changeID).Order("id ASC").Find(&models).Error
	if err != nil {
		return nil, err
	}
	out := make([]domain.Event, 0, len(models))
	for i := range models {
		out = append(out, domain.Event{
			ChangeID: models[i].ChangeID, EventType: models[i].EventType,
			ActorID: models[i].ActorID, ActorName: models[i].ActorName,
			Message: models[i].Message, CreatedAt: models[i].CreatedAt,
		})
	}
	return out, nil
}

func toModel(c *domain.Change) *changeModel {
	return &changeModel{
		ChangeID: c.ChangeID, Title: c.Title, Description: c.Description,
		ChangeType: string(c.ChangeType), RiskLevel: c.RiskLevel, Status: string(c.Status),
		ApplicationID: c.ApplicationID, ApplicationName: c.ApplicationName,
		BusinessLine: c.BusinessLine, Environment: c.Environment, Cluster: c.Cluster,
		ResourceIDs: c.ResourceIDs, Version: c.Version,
		OwnerID: c.OwnerID, OwnerName: c.OwnerName, ApprovalID: c.ApprovalID,
		ScheduledAt: c.ScheduledAt, ReleasePlan: c.ReleasePlan,
		RollbackPlan: c.RollbackPlan, VerifyChecklist: c.VerifyChecklist,
		ChangeReport: c.ChangeReport, AIRiskAnalysis: c.AIRiskAnalysis, AIRiskAnalyzedAt: c.AIRiskAnalyzedAt,
		FinishedAt: c.FinishedAt,
		CreatedAt:  c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}

func toDomain(m *changeModel) *domain.Change {
	return &domain.Change{
		ChangeID: m.ChangeID, Title: m.Title, Description: m.Description,
		ChangeType: domain.Type(m.ChangeType), RiskLevel: m.RiskLevel, Status: domain.Status(m.Status),
		ApplicationID: m.ApplicationID, ApplicationName: m.ApplicationName,
		BusinessLine: m.BusinessLine, Environment: m.Environment, Cluster: m.Cluster,
		ResourceIDs: m.ResourceIDs, Version: m.Version,
		OwnerID: m.OwnerID, OwnerName: m.OwnerName, ApprovalID: m.ApprovalID,
		ScheduledAt: m.ScheduledAt, ReleasePlan: m.ReleasePlan,
		RollbackPlan: m.RollbackPlan, VerifyChecklist: m.VerifyChecklist,
		ChangeReport: m.ChangeReport, AIRiskAnalysis: m.AIRiskAnalysis, AIRiskAnalyzedAt: m.AIRiskAnalyzedAt,
		FinishedAt: m.FinishedAt,
		CreatedAt:  m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

// StatsByApplication 同应用历史变更统计（批次 W4e 风险分析输入）。
func (r *Repository) StatsByApplication(ctx context.Context, applicationID, excludeChangeID string) (int64, int64, error) {
	var total int64
	err := r.db.WithContext(ctx).Model(&changeModel{}).
		Where("application_id = ? AND change_id <> ?", applicationID, excludeChangeID).
		Count(&total).Error
	if err != nil {
		return 0, 0, err
	}
	var rolledBack int64
	err = r.db.WithContext(ctx).Model(&changeModel{}).
		Where("application_id = ? AND change_id <> ? AND status = ?", applicationID, excludeChangeID, string(domain.StatusRolledBack)).
		Count(&rolledBack).Error
	if err != nil {
		return 0, 0, err
	}
	return total, rolledBack, nil
}
