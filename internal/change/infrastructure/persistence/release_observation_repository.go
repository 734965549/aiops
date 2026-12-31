package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/734965549/aiops/internal/change/application"
	"github.com/734965549/aiops/internal/change/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type releaseObservationModel struct {
	ID                   uint64    `gorm:"column:id;primaryKey"`
	ObservationID        string    `gorm:"column:observation_id"`
	EventID              string    `gorm:"column:event_id"`
	IntegrationAccountID string    `gorm:"column:integration_account_id"`
	CloudClusterID       string    `gorm:"column:cloud_cluster_id"`
	Namespace            string    `gorm:"column:namespace"`
	WorkloadKind         string    `gorm:"column:workload_kind"`
	WorkloadName         string    `gorm:"column:workload_name"`
	ObservedAt           time.Time `gorm:"column:observed_at"`
	HealthStatus         string    `gorm:"column:health_status"`
	Summary              []byte    `gorm:"column:summary;type:jsonb"`
	Events               []byte    `gorm:"column:events;type:jsonb"`
	Logs                 []byte    `gorm:"column:logs;type:jsonb"`
	Images               []byte    `gorm:"column:images;type:jsonb"`
	EventsStatus         string    `gorm:"column:events_status"`
	LogsStatus           string    `gorm:"column:logs_status"`
	ImagesStatus         string    `gorm:"column:images_status"`
	CreatedAt            time.Time `gorm:"column:created_at"`
	UpdatedAt            time.Time `gorm:"column:updated_at"`
}

func (releaseObservationModel) TableName() string { return "change_release_observation" }

// ReleaseObservationRepository 发版观测快照 GORM 仓储。
type ReleaseObservationRepository struct {
	db *gorm.DB
}

func NewReleaseObservationRepository(db *gorm.DB) *ReleaseObservationRepository {
	return &ReleaseObservationRepository{db: db}
}

var _ application.ReleaseObservationRepository = (*ReleaseObservationRepository)(nil)

func (r *ReleaseObservationRepository) Upsert(ctx context.Context, obs *domain.ReleaseObservation) error {
	if r == nil || r.db == nil {
		return errors.New("release observation repository is not configured")
	}
	if obs == nil || obs.EventID == "" {
		return domain.ErrInvalidReleaseEvent
	}
	m, err := toReleaseObservationModel(obs)
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "event_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"observed_at", "health_status", "summary", "events", "logs", "images",
			"events_status", "logs_status", "images_status", "updated_at",
		}),
	}).Create(m).Error
}

func (r *ReleaseObservationRepository) ListByEventIDs(ctx context.Context, eventIDs []string) ([]domain.ReleaseObservation, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("release observation repository is not configured")
	}
	if len(eventIDs) == 0 {
		return []domain.ReleaseObservation{}, nil
	}
	var rows []releaseObservationModel
	if err := r.db.WithContext(ctx).Where("event_id IN ?", eventIDs).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.ReleaseObservation, 0, len(rows))
	for i := range rows {
		out = append(out, *toReleaseObservationDomain(&rows[i]))
	}
	return out, nil
}

func (r *ReleaseObservationRepository) GetByEventID(ctx context.Context, eventID string) (*domain.ReleaseObservation, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("release observation repository is not configured")
	}
	var row releaseObservationModel
	err := r.db.WithContext(ctx).Where("event_id = ?", eventID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrReleaseObservationNotFound
	}
	if err != nil {
		return nil, err
	}
	return toReleaseObservationDomain(&row), nil
}

func toReleaseObservationModel(obs *domain.ReleaseObservation) (*releaseObservationModel, error) {
	summary, err := json.Marshal(obs.Summary)
	if err != nil {
		return nil, err
	}
	events, err := json.Marshal(nonNilObservationEvents(obs.Events))
	if err != nil {
		return nil, err
	}
	logs, err := json.Marshal(nonNilObservationLogs(obs.Logs))
	if err != nil {
		return nil, err
	}
	images, err := json.Marshal(nonNilImageMetadata(obs.Images))
	if err != nil {
		return nil, err
	}
	observedAt := obs.ObservedAt.UTC()
	createdAt := obs.CreatedAt
	if createdAt.IsZero() {
		createdAt = observedAt
	}
	updatedAt := obs.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = observedAt
	}
	return &releaseObservationModel{
		ObservationID: obs.ObservationID, EventID: obs.EventID,
		IntegrationAccountID: obs.IntegrationAccountID, CloudClusterID: obs.CloudClusterID,
		Namespace: obs.Namespace, WorkloadKind: obs.WorkloadKind, WorkloadName: obs.WorkloadName,
		ObservedAt: observedAt, HealthStatus: obs.HealthStatus,
		Summary: summary, Events: events, Logs: logs, Images: images,
		EventsStatus: obs.EventsStatus, LogsStatus: obs.LogsStatus, ImagesStatus: obs.ImagesStatus,
		CreatedAt: createdAt.UTC(), UpdatedAt: updatedAt.UTC(),
	}, nil
}

func toReleaseObservationDomain(m *releaseObservationModel) *domain.ReleaseObservation {
	out := &domain.ReleaseObservation{
		ObservationID: m.ObservationID, EventID: m.EventID,
		IntegrationAccountID: m.IntegrationAccountID, CloudClusterID: m.CloudClusterID,
		Namespace: m.Namespace, WorkloadKind: m.WorkloadKind, WorkloadName: m.WorkloadName,
		ObservedAt: m.ObservedAt, HealthStatus: m.HealthStatus,
		EventsStatus: m.EventsStatus, LogsStatus: m.LogsStatus, ImagesStatus: m.ImagesStatus,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
	_ = json.Unmarshal(m.Summary, &out.Summary)
	_ = json.Unmarshal(m.Events, &out.Events)
	_ = json.Unmarshal(m.Logs, &out.Logs)
	_ = json.Unmarshal(m.Images, &out.Images)
	if out.Events == nil {
		out.Events = []domain.ReleaseObservedEvent{}
	}
	if out.Logs == nil {
		out.Logs = []domain.ReleaseObservedLog{}
	}
	if out.Images == nil {
		out.Images = []domain.ReleaseImageMetadata{}
	}
	return out
}

func nonNilObservationEvents(in []domain.ReleaseObservedEvent) []domain.ReleaseObservedEvent {
	if in == nil {
		return []domain.ReleaseObservedEvent{}
	}
	return in
}

func nonNilObservationLogs(in []domain.ReleaseObservedLog) []domain.ReleaseObservedLog {
	if in == nil {
		return []domain.ReleaseObservedLog{}
	}
	return in
}

func nonNilImageMetadata(in []domain.ReleaseImageMetadata) []domain.ReleaseImageMetadata {
	if in == nil {
		return []domain.ReleaseImageMetadata{}
	}
	return in
}
