package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/change/application"
	"github.com/734965549/aiops/internal/change/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type releaseEventModel struct {
	ID            uint64     `gorm:"column:id;primaryKey"`
	EventID       string     `gorm:"column:event_id"`
	SourceID      string     `gorm:"column:source_id"`
	ExternalID    string     `gorm:"column:external_id"`
	ApplicationID string     `gorm:"column:application_id"`
	ServiceName   string     `gorm:"column:service_name"`
	Environment   string     `gorm:"column:environment"`
	ClusterID     string     `gorm:"column:cluster_id"`
	Namespace     string     `gorm:"column:namespace"`
	WorkloadKind  string     `gorm:"column:workload_kind"`
	WorkloadName  string     `gorm:"column:workload_name"`
	ImagesBefore  []byte     `gorm:"column:images_before;type:jsonb"`
	ImagesAfter   []byte     `gorm:"column:images_after;type:jsonb"`
	Kind          string     `gorm:"column:kind"`
	StartedAt     time.Time  `gorm:"column:started_at"`
	FinishedAt    *time.Time `gorm:"column:finished_at"`
	Status        string     `gorm:"column:status"`
	OperatorName  string     `gorm:"column:operator_name"`
	CommitID      string     `gorm:"column:commit_id"`
	ChangeURL     string     `gorm:"column:change_url"`
	ChangeID      string     `gorm:"column:change_id"`
	Origin        string     `gorm:"column:origin"`
	CreatedAt     time.Time  `gorm:"column:created_at"`
	UpdatedAt     time.Time  `gorm:"column:updated_at"`
}

func (releaseEventModel) TableName() string { return "change_release_event" }

// ReleaseEventRepository 发版事件 GORM 仓储。
type ReleaseEventRepository struct {
	db *gorm.DB
}

func NewReleaseEventRepository(db *gorm.DB) *ReleaseEventRepository {
	return &ReleaseEventRepository{db: db}
}

var _ application.ReleaseEventRepository = (*ReleaseEventRepository)(nil)

func (r *ReleaseEventRepository) CreateManual(ctx context.Context, event *domain.ReleaseEvent) error {
	if r == nil || r.db == nil {
		return errors.New("release event repository is not configured")
	}
	if event == nil {
		return domain.ErrInvalidReleaseEvent
	}
	m := toReleaseEventModel(event)
	if err := r.db.WithContext(ctx).Create(m).Error; err != nil {
		return database.MapUniqueViolation(err, domain.ErrReleaseEventExists)
	}
	return nil
}

// UpsertDetected 按 (source_id, external_id) 幂等写入；已存在时只允许状态向前推进。
func (r *ReleaseEventRepository) UpsertDetected(ctx context.Context, event *domain.ReleaseEvent) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("release event repository is not configured")
	}
	if event == nil {
		return false, domain.ErrInvalidReleaseEvent
	}
	created := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		m := toReleaseEventModel(event)
		res := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "source_id"}, {Name: "external_id"}},
			DoNothing: true,
		}).Create(m)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected > 0 {
			created = true
			return nil
		}
		var existing releaseEventModel
		if err := tx.Where("source_id = ? AND external_id = ?", event.SourceID, event.ExternalID).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return domain.ErrReleaseEventExists
			}
			return err
		}
		from := domain.ReleaseStatus(existing.Status)
		to := domain.ReleaseStatus(event.Status)
		if from == to || !domain.ReleaseStatusCanAdvance(from, to) {
			return nil
		}
		return tx.Model(&releaseEventModel{}).Where("id = ? AND status = ?", existing.ID, existing.Status).Updates(map[string]any{
			"status":      string(to),
			"finished_at": event.FinishedAt,
			"updated_at":  event.UpdatedAt,
		}).Error
	})
	return created, err
}

func (r *ReleaseEventRepository) AdvanceStatus(ctx context.Context, sourceID, externalID string, status domain.ReleaseStatus, finishedAt *time.Time, at time.Time) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("release event repository is not configured")
	}
	if status == domain.ReleaseStatusRunning || !status.IsValid() {
		return false, nil
	}
	res := r.db.WithContext(ctx).Model(&releaseEventModel{}).
		Where("source_id = ? AND external_id = ? AND status = ?", sourceID, externalID, string(domain.ReleaseStatusRunning)).
		Updates(map[string]any{
			"status":      string(status),
			"finished_at": finishedAt,
			"updated_at":  at.UTC(),
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

func (r *ReleaseEventRepository) List(ctx context.Context, filter application.ReleaseEventFilter) ([]domain.ReleaseEvent, int64, error) {
	if r == nil || r.db == nil {
		return nil, 0, errors.New("release event repository is not configured")
	}
	q := r.applyFilter(r.db.WithContext(ctx).Model(&releaseEventModel{}), filter)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []releaseEventModel
	listQuery := r.applyFilter(r.db.WithContext(ctx).Model(&releaseEventModel{}), filter).
		Order("started_at DESC, id DESC")
	if filter.Limit > 0 {
		listQuery = listQuery.Limit(filter.Limit)
	}
	if filter.Offset > 0 {
		listQuery = listQuery.Offset(filter.Offset)
	}
	if err := listQuery.Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]domain.ReleaseEvent, 0, len(rows))
	for i := range rows {
		out = append(out, toReleaseEventDomain(&rows[i]))
	}
	return out, total, nil
}

// UpdateEnrichment 只补充空白的 operator_name/commit_id/change_url，不覆盖已有值与事实字段。
func (r *ReleaseEventRepository) UpdateEnrichment(ctx context.Context, eventID, operatorName, commitID, changeURL string, at time.Time) (bool, error) {
	if r == nil || r.db == nil {
		return false, errors.New("release event repository is not configured")
	}
	eventID = strings.TrimSpace(eventID)
	if eventID == "" {
		return false, nil
	}
	updated := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row releaseEventModel
		if err := tx.Where("event_id = ?", eventID).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		changed := false
		if strings.TrimSpace(row.OperatorName) == "" && strings.TrimSpace(operatorName) != "" {
			row.OperatorName = strings.TrimSpace(operatorName)
			changed = true
		}
		if strings.TrimSpace(row.CommitID) == "" && strings.TrimSpace(commitID) != "" {
			row.CommitID = strings.TrimSpace(commitID)
			changed = true
		}
		if strings.TrimSpace(row.ChangeURL) == "" && strings.TrimSpace(changeURL) != "" {
			row.ChangeURL = strings.TrimSpace(changeURL)
			changed = true
		}
		if !changed {
			return nil
		}
		row.UpdatedAt = at.UTC()
		if err := tx.Save(&row).Error; err != nil {
			return err
		}
		updated = true
		return nil
	})
	return updated, err
}

func (r *ReleaseEventRepository) applyFilter(q *gorm.DB, filter application.ReleaseEventFilter) *gorm.DB {
	eq := []struct {
		col string
		val string
	}{
		{"service_name", filter.ServiceName},
		{"environment", filter.Environment},
		{"cluster_id", filter.ClusterID},
		{"namespace", filter.Namespace},
		{"workload_kind", filter.WorkloadKind},
		{"workload_name", filter.WorkloadName},
		{"application_id", filter.ApplicationID},
		{"kind", filter.Kind},
		{"status", filter.Status},
		{"origin", filter.Origin},
	}
	for _, item := range eq {
		if v := strings.TrimSpace(item.val); v != "" {
			q = q.Where(item.col+" = ?", v)
		}
	}
	if filter.StartedFrom != nil {
		q = q.Where("started_at >= ?", filter.StartedFrom.UTC())
	}
	if filter.StartedTo != nil {
		q = q.Where("started_at <= ?", filter.StartedTo.UTC())
	}
	return q
}

func toReleaseEventModel(e *domain.ReleaseEvent) *releaseEventModel {
	before, _ := json.Marshal(nonNilStrings(e.ImagesBefore))
	after, _ := json.Marshal(nonNilStrings(e.ImagesAfter))
	return &releaseEventModel{
		EventID: e.EventID, SourceID: e.SourceID, ExternalID: e.ExternalID,
		ApplicationID: e.ApplicationID, ServiceName: e.ServiceName, Environment: e.Environment,
		ClusterID: e.ClusterID, Namespace: e.Namespace, WorkloadKind: e.WorkloadKind, WorkloadName: e.WorkloadName,
		ImagesBefore: before, ImagesAfter: after,
		Kind: string(e.Kind), StartedAt: e.StartedAt.UTC(), FinishedAt: e.FinishedAt,
		Status: string(e.Status), OperatorName: e.OperatorName, CommitID: e.CommitID,
		ChangeURL: e.ChangeURL, ChangeID: e.ChangeID, Origin: string(e.Origin),
		CreatedAt: e.CreatedAt.UTC(), UpdatedAt: e.UpdatedAt.UTC(),
	}
}

func toReleaseEventDomain(m *releaseEventModel) domain.ReleaseEvent {
	return domain.ReleaseEvent{
		EventID: m.EventID, SourceID: m.SourceID, ExternalID: m.ExternalID,
		ApplicationID: m.ApplicationID, ServiceName: m.ServiceName, Environment: m.Environment,
		ClusterID: m.ClusterID, Namespace: m.Namespace, WorkloadKind: m.WorkloadKind, WorkloadName: m.WorkloadName,
		ImagesBefore: unmarshalStringList(m.ImagesBefore), ImagesAfter: unmarshalStringList(m.ImagesAfter),
		Kind: domain.ReleaseKind(m.Kind), StartedAt: m.StartedAt, FinishedAt: m.FinishedAt,
		Status: domain.ReleaseStatus(m.Status), OperatorName: m.OperatorName, CommitID: m.CommitID,
		ChangeURL: m.ChangeURL, ChangeID: m.ChangeID, Origin: domain.ReleaseOrigin(m.Origin),
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

func nonNilStrings(items []string) []string {
	if items == nil {
		return []string{}
	}
	return items
}

func unmarshalStringList(raw []byte) []string {
	if len(raw) == 0 {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return []string{}
	}
	if out == nil {
		return []string{}
	}
	return out
}
