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

type releaseWorkloadStateModel struct {
	ID                   uint64    `gorm:"column:id;primaryKey"`
	IntegrationAccountID string    `gorm:"column:integration_account_id"`
	Region               string    `gorm:"column:region"`
	CloudClusterID       string    `gorm:"column:cloud_cluster_id"`
	Namespace            string    `gorm:"column:namespace"`
	WorkloadKind         string    `gorm:"column:workload_kind"`
	WorkloadName         string    `gorm:"column:workload_name"`
	ActiveRevision       string    `gorm:"column:active_revision"`
	ActiveReplicaSet     string    `gorm:"column:active_replicaset"`
	Images               []byte    `gorm:"column:images;type:jsonb"`
	ImageDigests         []byte    `gorm:"column:image_digests;type:jsonb"`
	ObservedAt           time.Time `gorm:"column:observed_at"`
	CreatedAt            time.Time `gorm:"column:created_at"`
	UpdatedAt            time.Time `gorm:"column:updated_at"`
}

func (releaseWorkloadStateModel) TableName() string { return "change_release_workload_state" }

// ReleaseWorkloadStateRepository 工作负载当前状态 GORM 仓储。
type ReleaseWorkloadStateRepository struct {
	db *gorm.DB
}

func NewReleaseWorkloadStateRepository(db *gorm.DB) *ReleaseWorkloadStateRepository {
	return &ReleaseWorkloadStateRepository{db: db}
}

var _ application.ReleaseWorkloadStateRepository = (*ReleaseWorkloadStateRepository)(nil)

func (r *ReleaseWorkloadStateRepository) ListByCluster(ctx context.Context, accountID, region, cloudClusterID string) ([]domain.ReleaseWorkloadState, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("release workload state repository is not configured")
	}
	var rows []releaseWorkloadStateModel
	err := r.db.WithContext(ctx).
		Where("integration_account_id = ? AND region = ? AND cloud_cluster_id = ?", accountID, region, cloudClusterID).
		Order("namespace ASC, workload_kind ASC, workload_name ASC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]domain.ReleaseWorkloadState, 0, len(rows))
	for i := range rows {
		out = append(out, toReleaseWorkloadStateDomain(&rows[i]))
	}
	return out, nil
}

func (r *ReleaseWorkloadStateRepository) UpsertStates(ctx context.Context, states []domain.ReleaseWorkloadState) error {
	if r == nil || r.db == nil {
		return errors.New("release workload state repository is not configured")
	}
	if len(states) == 0 {
		return nil
	}
	rows := make([]releaseWorkloadStateModel, 0, len(states))
	for i := range states {
		rows = append(rows, *toReleaseWorkloadStateModel(&states[i]))
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "integration_account_id"}, {Name: "region"}, {Name: "cloud_cluster_id"},
			{Name: "namespace"}, {Name: "workload_kind"}, {Name: "workload_name"},
		},
		DoUpdates: clause.AssignmentColumns([]string{
			"active_revision", "active_replicaset", "images", "image_digests", "observed_at", "updated_at",
		}),
	}).Create(&rows).Error
}

func toReleaseWorkloadStateModel(s *domain.ReleaseWorkloadState) *releaseWorkloadStateModel {
	images, _ := json.Marshal(nonNilStrings(s.Images))
	digests, _ := json.Marshal(nonNilStrings(s.ImageDigests))
	observedAt := s.ObservedAt.UTC()
	createdAt := s.CreatedAt
	if createdAt.IsZero() {
		createdAt = observedAt
	}
	updatedAt := s.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = observedAt
	}
	return &releaseWorkloadStateModel{
		IntegrationAccountID: s.IntegrationAccountID, Region: s.Region, CloudClusterID: s.CloudClusterID,
		Namespace: s.Namespace, WorkloadKind: s.WorkloadKind, WorkloadName: s.WorkloadName,
		ActiveRevision: s.ActiveRevision, ActiveReplicaSet: s.ActiveReplicaSet,
		Images: images, ImageDigests: digests,
		ObservedAt: observedAt, CreatedAt: createdAt.UTC(), UpdatedAt: updatedAt.UTC(),
	}
}

func toReleaseWorkloadStateDomain(m *releaseWorkloadStateModel) domain.ReleaseWorkloadState {
	return domain.ReleaseWorkloadState{
		IntegrationAccountID: m.IntegrationAccountID, Region: m.Region, CloudClusterID: m.CloudClusterID,
		Namespace: m.Namespace, WorkloadKind: m.WorkloadKind, WorkloadName: m.WorkloadName,
		ActiveRevision: m.ActiveRevision, ActiveReplicaSet: m.ActiveReplicaSet,
		Images: unmarshalStringList(m.Images), ImageDigests: unmarshalStringList(m.ImageDigests),
		ObservedAt: m.ObservedAt, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}
