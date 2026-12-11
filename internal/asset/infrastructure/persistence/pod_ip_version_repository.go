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

type podIPVersionModel struct {
	database.BaseModel
	VersionID            string     `gorm:"column:version_id;type:varchar(36);not null"`
	IntegrationAccountID string     `gorm:"column:integration_account_id;type:varchar(64);not null"`
	ClusterResourceID    string     `gorm:"column:cluster_resource_id;type:varchar(36);not null"`
	CloudClusterID       string     `gorm:"column:cloud_cluster_id;type:varchar(128);not null"`
	Namespace            string     `gorm:"column:namespace;type:varchar(253);not null"`
	PodName              string     `gorm:"column:pod_name;type:varchar(253);not null"`
	PodUID               string     `gorm:"column:pod_uid;type:varchar(64);not null"`
	PodIP                string     `gorm:"column:pod_ip;type:varchar(64);not null"`
	NodeName             string     `gorm:"column:node_name;type:varchar(253);not null"`
	WorkloadKind         string     `gorm:"column:workload_kind;type:varchar(64);not null"`
	WorkloadName         string     `gorm:"column:workload_name;type:varchar(253);not null"`
	FirstSeenAt          time.Time  `gorm:"column:first_seen_at;not null"`
	LastSeenAt           time.Time  `gorm:"column:last_seen_at;not null"`
	DeletedAt            *time.Time `gorm:"column:deleted_at"`
}

func (podIPVersionModel) TableName() string { return "asset_pod_ip_version" }

// podIPVersionBatchSize 是批量 touch/插入的分块大小，避免超长 IN 列表与参数上限。
const podIPVersionBatchSize = 500

// PodIPVersionRepository 是 Pod IP 时间版本清单的 GORM 仓储。
type PodIPVersionRepository struct {
	db *gorm.DB
}

func NewPodIPVersionRepository(db *gorm.DB) *PodIPVersionRepository {
	return &PodIPVersionRepository{db: db}
}

var _ domain.PodIPVersionRepository = (*PodIPVersionRepository)(nil)

func (r *PodIPVersionRepository) ready() error {
	if r == nil || r.db == nil {
		return errors.New("asset pod ip version repository is not configured")
	}
	return nil
}

func (r *PodIPVersionRepository) ReconcileCluster(ctx context.Context, base domain.PodIPVersion, observed []domain.ObservedPod, observedAt time.Time) (domain.PodVersionReconcileResult, error) {
	if err := r.ready(); err != nil {
		return domain.PodVersionReconcileResult{}, err
	}
	base.ClusterResourceID = strings.TrimSpace(base.ClusterResourceID)
	if base.ClusterResourceID == "" || strings.TrimSpace(base.IntegrationAccountID) == "" {
		return domain.PodVersionReconcileResult{}, errors.New("pod ip version: account and cluster resource are required")
	}
	var result domain.PodVersionReconcileResult
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var rows []podIPVersionModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("cluster_resource_id = ? AND deleted_at IS NULL", base.ClusterResourceID).Find(&rows).Error; err != nil {
			return err
		}
		open := make([]domain.PodIPVersion, 0, len(rows))
		previous := make(map[string]podIPVersionModel, len(rows))
		for _, row := range rows {
			open = append(open, toPodIPVersionDomain(row))
			previous[row.VersionID] = row
		}
		plan := domain.ReconcilePodVersions(base, open, observed, observedAt, uuid.NewString)
		// 先关闭旧版本再插入新版本：部分唯一索引限制每个 Pod 同一时刻只有一个开放版本。
		for _, closed := range plan.Close {
			if err := tx.Model(&podIPVersionModel{}).Where("version_id = ?", closed.VersionID).
				Updates(map[string]any{"deleted_at": closed.DeletedAt, "updated_at": observedAt}).Error; err != nil {
				return err
			}
		}
		if err := applyPodTouches(tx, plan.Touch, previous, observedAt); err != nil {
			return err
		}
		if len(plan.Insert) > 0 {
			models := make([]podIPVersionModel, 0, len(plan.Insert))
			for _, version := range plan.Insert {
				models = append(models, toPodIPVersionModel(version))
			}
			if err := tx.CreateInBatches(&models, podIPVersionBatchSize).Error; err != nil {
				return err
			}
		}
		result = domain.PodVersionReconcileResult{Inserted: len(plan.Insert), Touched: len(plan.Touch), Closed: len(plan.Close)}
		return nil
	})
	return result, err
}

// applyPodTouches 刷新仍存活版本的 last_seen_at：元数据未变的批量一条 UPDATE，元数据变化的逐行更新。
func applyPodTouches(tx *gorm.DB, touches []domain.PodIPVersion, previous map[string]podIPVersionModel, observedAt time.Time) error {
	unchanged := make([]string, 0, len(touches))
	for _, touch := range touches {
		old := previous[touch.VersionID]
		if old.NodeName == touch.NodeName && old.WorkloadKind == touch.WorkloadKind && old.WorkloadName == touch.WorkloadName {
			unchanged = append(unchanged, touch.VersionID)
			continue
		}
		if err := tx.Model(&podIPVersionModel{}).Where("version_id = ?", touch.VersionID).Updates(map[string]any{
			"last_seen_at": observedAt, "node_name": touch.NodeName, "workload_kind": touch.WorkloadKind,
			"workload_name": touch.WorkloadName, "updated_at": observedAt,
		}).Error; err != nil {
			return err
		}
	}
	for start := 0; start < len(unchanged); start += podIPVersionBatchSize {
		end := start + podIPVersionBatchSize
		if end > len(unchanged) {
			end = len(unchanged)
		}
		if err := tx.Model(&podIPVersionModel{}).Where("version_id IN ?", unchanged[start:end]).
			Updates(map[string]any{"last_seen_at": observedAt, "updated_at": observedAt}).Error; err != nil {
			return err
		}
	}
	return nil
}

func (r *PodIPVersionRepository) FindByIPAt(ctx context.Context, integrationAccountID, podIP string, at time.Time, slack time.Duration) ([]domain.PodIPVersion, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	integrationAccountID, podIP = strings.TrimSpace(integrationAccountID), strings.TrimSpace(podIP)
	if integrationAccountID == "" || podIP == "" {
		return []domain.PodIPVersion{}, nil
	}
	var rows []podIPVersionModel
	err := r.db.WithContext(ctx).
		Where("integration_account_id = ? AND pod_ip = ?", integrationAccountID, podIP).
		Where("first_seen_at <= ? AND COALESCE(deleted_at, last_seen_at) >= ?", at.Add(slack), at.Add(-slack)).
		Order("first_seen_at ASC, id ASC").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]domain.PodIPVersion, 0, len(rows))
	for _, row := range rows {
		out = append(out, toPodIPVersionDomain(row))
	}
	return out, nil
}

func (r *PodIPVersionRepository) LatestObservedAt(ctx context.Context, integrationAccountID string) (time.Time, bool, error) {
	if err := r.ready(); err != nil {
		return time.Time{}, false, err
	}
	var latest *time.Time
	err := r.db.WithContext(ctx).Model(&podIPVersionModel{}).
		Where("integration_account_id = ?", strings.TrimSpace(integrationAccountID)).
		Select("MAX(GREATEST(last_seen_at, COALESCE(deleted_at, last_seen_at)))").Scan(&latest).Error
	if err != nil || latest == nil {
		return time.Time{}, false, err
	}
	return *latest, true, nil
}

func (r *PodIPVersionRepository) PurgeBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	res := r.db.WithContext(ctx).
		Where("COALESCE(deleted_at, last_seen_at) < ?", cutoff).Delete(&podIPVersionModel{})
	return res.RowsAffected, res.Error
}

func toPodIPVersionModel(version domain.PodIPVersion) podIPVersionModel {
	return podIPVersionModel{
		VersionID: version.VersionID, IntegrationAccountID: version.IntegrationAccountID,
		ClusterResourceID: version.ClusterResourceID, CloudClusterID: version.CloudClusterID,
		Namespace: version.Namespace, PodName: version.PodName, PodUID: version.PodUID, PodIP: version.PodIP,
		NodeName: version.NodeName, WorkloadKind: version.WorkloadKind, WorkloadName: version.WorkloadName,
		FirstSeenAt: version.FirstSeenAt, LastSeenAt: version.LastSeenAt, DeletedAt: version.DeletedAt,
	}
}

func toPodIPVersionDomain(row podIPVersionModel) domain.PodIPVersion {
	return domain.PodIPVersion{
		VersionID: row.VersionID, IntegrationAccountID: row.IntegrationAccountID,
		ClusterResourceID: row.ClusterResourceID, CloudClusterID: row.CloudClusterID,
		Namespace: row.Namespace, PodName: row.PodName, PodUID: row.PodUID, PodIP: row.PodIP,
		NodeName: row.NodeName, WorkloadKind: row.WorkloadKind, WorkloadName: row.WorkloadName,
		FirstSeenAt: row.FirstSeenAt, LastSeenAt: row.LastSeenAt, DeletedAt: row.DeletedAt,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}
