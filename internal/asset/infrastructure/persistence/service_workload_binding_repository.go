package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/database"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type serviceWorkloadBindingModel struct {
	database.BaseModel
	BindingID            string    `gorm:"column:binding_id;type:varchar(36);not null"`
	IntegrationAccountID string    `gorm:"column:integration_account_id;type:varchar(64);not null"`
	ServiceName          string    `gorm:"column:service_name;type:varchar(256);not null"`
	ClusterName          string    `gorm:"column:cluster_name;type:varchar(253);not null"`
	Namespace            string    `gorm:"column:namespace;type:varchar(253);not null"`
	WorkloadKind         string    `gorm:"column:workload_kind;type:varchar(64);not null"`
	WorkloadName         string    `gorm:"column:workload_name;type:varchar(253);not null"`
	Source               string    `gorm:"column:source;type:varchar(32);not null"`
	ObservationCount     int64     `gorm:"column:observation_count;not null"`
	FirstSeenAt          time.Time `gorm:"column:first_seen_at;not null"`
	LastSeenAt           time.Time `gorm:"column:last_seen_at;not null"`
}

func (serviceWorkloadBindingModel) TableName() string { return "asset_service_workload_binding" }

const serviceWorkloadBindingBatchSize = 200

// ServiceWorkloadBindingRepository 是服务名-工作负载机器观测绑定的 GORM 仓储。
type ServiceWorkloadBindingRepository struct {
	db *gorm.DB
}

func NewServiceWorkloadBindingRepository(db *gorm.DB) *ServiceWorkloadBindingRepository {
	return &ServiceWorkloadBindingRepository{db: db}
}

var _ domain.ServiceWorkloadBindingRepository = (*ServiceWorkloadBindingRepository)(nil)

func (r *ServiceWorkloadBindingRepository) ready() error {
	if r == nil || r.db == nil {
		return errors.New("asset service workload binding repository is not configured")
	}
	return nil
}

func (r *ServiceWorkloadBindingRepository) RecordObservations(ctx context.Context, observations []domain.ObservedServiceWorkload, observedAt time.Time) (int, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	aggregated := domain.AggregateBindableObservations(observations)
	if len(aggregated) == 0 {
		return 0, nil
	}
	models := make([]serviceWorkloadBindingModel, 0, len(aggregated))
	for _, observation := range aggregated {
		models = append(models, serviceWorkloadBindingModel{
			BindingID: uuid.NewString(), IntegrationAccountID: observation.AccountID, ServiceName: observation.ServiceName,
			ClusterName: observation.ClusterName, Namespace: observation.Namespace, WorkloadKind: observation.WorkloadKind,
			WorkloadName: observation.WorkloadName, Source: domain.ServiceWorkloadBindingSourceSigNozK8sAttributes,
			ObservationCount: int64(observation.Count), FirstSeenAt: observedAt, LastSeenAt: observedAt,
		})
	}
	// 冲突时累加计数并刷新 last_seen_at；first_seen_at/binding_id 保持首次值。
	// ON CONFLICT 走原生 upsert，BaseModel 钩子不覆盖冲突分支，故显式维护 updated_at。
	err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "integration_account_id"}, {Name: "service_name"}, {Name: "cluster_name"}, {Name: "namespace"}, {Name: "workload_kind"}, {Name: "workload_name"}},
		DoUpdates: clause.Assignments(map[string]any{
			"observation_count": gorm.Expr("asset_service_workload_binding.observation_count + EXCLUDED.observation_count"),
			"last_seen_at":      observedAt,
			"updated_at":        observedAt,
		}),
	}).CreateInBatches(&models, serviceWorkloadBindingBatchSize).Error
	if err != nil {
		return 0, err
	}
	return len(models), nil
}

func (r *ServiceWorkloadBindingRepository) ListByWorkload(ctx context.Context, namespace, workloadKind, workloadName string, since time.Time) ([]domain.ServiceWorkloadBinding, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	namespace, workloadKind, workloadName = strings.TrimSpace(namespace), strings.TrimSpace(workloadKind), strings.TrimSpace(workloadName)
	if namespace == "" || workloadKind == "" || workloadName == "" {
		return []domain.ServiceWorkloadBinding{}, nil
	}
	var rows []serviceWorkloadBindingModel
	err := r.db.WithContext(ctx).
		Where("namespace = ? AND workload_kind = ? AND workload_name = ? AND last_seen_at >= ?", namespace, workloadKind, workloadName, since).
		Order("last_seen_at DESC, id ASC").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]domain.ServiceWorkloadBinding, 0, len(rows))
	for _, row := range rows {
		out = append(out, serviceWorkloadBindingFromModel(row))
	}
	return out, nil
}

func serviceWorkloadBindingFromModel(row serviceWorkloadBindingModel) domain.ServiceWorkloadBinding {
	return domain.ServiceWorkloadBinding{
		BindingID: row.BindingID, IntegrationAccountID: row.IntegrationAccountID, ServiceName: row.ServiceName,
		ClusterName: row.ClusterName, Namespace: row.Namespace, WorkloadKind: row.WorkloadKind, WorkloadName: row.WorkloadName,
		Source: row.Source, ObservationCount: row.ObservationCount, FirstSeenAt: row.FirstSeenAt, LastSeenAt: row.LastSeenAt,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func (r *ServiceWorkloadBindingRepository) ListByServiceName(ctx context.Context, serviceName string, since time.Time) ([]domain.ServiceWorkloadBinding, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	serviceName = strings.TrimSpace(serviceName)
	if serviceName == "" {
		return []domain.ServiceWorkloadBinding{}, nil
	}
	var rows []serviceWorkloadBindingModel
	err := r.db.WithContext(ctx).
		Where("service_name = ? AND last_seen_at >= ?", serviceName, since).
		Order("last_seen_at DESC, id ASC").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]domain.ServiceWorkloadBinding, 0, len(rows))
	for _, row := range rows {
		out = append(out, serviceWorkloadBindingFromModel(row))
	}
	return out, nil
}

func (r *ServiceWorkloadBindingRepository) PurgeBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	res := r.db.WithContext(ctx).Where("last_seen_at < ?", cutoff).Delete(&serviceWorkloadBindingModel{})
	return res.RowsAffected, res.Error
}
