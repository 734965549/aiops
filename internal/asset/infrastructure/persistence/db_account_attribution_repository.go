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

type dbAccountAttributionModel struct {
	database.BaseModel
	AttributionID        string     `gorm:"column:attribution_id;type:varchar(36);not null"`
	IntegrationAccountID string     `gorm:"column:integration_account_id;type:varchar(64);not null"`
	Region               string     `gorm:"column:region;type:varchar(64);not null"`
	InstanceID           string     `gorm:"column:instance_id;type:varchar(128);not null"`
	AccountName          string     `gorm:"column:account_name;type:varchar(128);not null"`
	DatabaseName         string     `gorm:"column:database_name;type:varchar(128);not null;default:''"`
	ClusterName          string     `gorm:"column:cluster_name;type:varchar(253);not null;default:''"`
	Namespace            string     `gorm:"column:namespace;type:varchar(253);not null;default:''"`
	WorkloadKind         string     `gorm:"column:workload_kind;type:varchar(64);not null;default:''"`
	WorkloadName         string     `gorm:"column:workload_name;type:varchar(253);not null;default:''"`
	ApplicationID        string     `gorm:"column:application_id;type:varchar(36);not null;default:''"`
	IsShared             bool       `gorm:"column:is_shared;not null;default:false"`
	Status               string     `gorm:"column:status;type:varchar(16);not null"`
	Source               string     `gorm:"column:source;type:varchar(32);not null"`
	ObservationCount     int64      `gorm:"column:observation_count;not null"`
	FirstSeenAt          time.Time  `gorm:"column:first_seen_at;not null"`
	LastSeenAt           time.Time  `gorm:"column:last_seen_at;not null"`
	ConfirmedBy          string     `gorm:"column:confirmed_by;type:varchar(64);not null;default:''"`
	ConfirmedAt          *time.Time `gorm:"column:confirmed_at"`
	Note                 string     `gorm:"column:note;type:varchar(512);not null;default:''"`
}

func (dbAccountAttributionModel) TableName() string { return "asset_db_account_attribution" }

const dbAccountAttributionBatchSize = 100

// DBAccountAttributionRepository 是数据库账号归属登记的 GORM 仓储。
type DBAccountAttributionRepository struct {
	db *gorm.DB
}

func NewDBAccountAttributionRepository(db *gorm.DB) *DBAccountAttributionRepository {
	return &DBAccountAttributionRepository{db: db}
}

var _ domain.DBAccountAttributionRepository = (*DBAccountAttributionRepository)(nil)

func (r *DBAccountAttributionRepository) ready() error {
	if r == nil || r.db == nil {
		return errors.New("db account attribution repository is not configured")
	}
	return nil
}

func normalizeObservation(obs domain.ObservedDBAccountWorkload) domain.ObservedDBAccountWorkload {
	obs.IntegrationAccountID = strings.TrimSpace(obs.IntegrationAccountID)
	obs.Region = strings.TrimSpace(obs.Region)
	obs.InstanceID = strings.TrimSpace(obs.InstanceID)
	obs.AccountName = strings.TrimSpace(obs.AccountName)
	obs.DatabaseName = strings.TrimSpace(obs.DatabaseName)
	obs.ClusterName = strings.TrimSpace(obs.ClusterName)
	obs.Namespace = strings.TrimSpace(obs.Namespace)
	obs.WorkloadKind = strings.TrimSpace(obs.WorkloadKind)
	obs.WorkloadName = strings.TrimSpace(obs.WorkloadName)
	return obs
}

func (r *DBAccountAttributionRepository) RecordCooccurrence(ctx context.Context, observations []domain.ObservedDBAccountWorkload, observedAt time.Time) (int, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	// 内存聚合：同一身份键一次采集可能重复出现（多个会话/多个 pid），先合并计数。
	type identityKey struct {
		account, instance, name, namespace, kind, workload string
	}
	merged := map[identityKey]domain.ObservedDBAccountWorkload{}
	counts := map[identityKey]int64{}
	for _, raw := range observations {
		obs := normalizeObservation(raw)
		if obs.IntegrationAccountID == "" || obs.InstanceID == "" || obs.AccountName == "" || obs.Namespace == "" || obs.WorkloadName == "" {
			continue
		}
		key := identityKey{obs.IntegrationAccountID, obs.InstanceID, obs.AccountName, obs.Namespace, obs.WorkloadKind, obs.WorkloadName}
		if existing, ok := merged[key]; ok {
			if existing.DatabaseName == "" {
				existing.DatabaseName = obs.DatabaseName
			}
			if existing.ClusterName == "" {
				existing.ClusterName = obs.ClusterName
			}
			merged[key] = existing
		} else {
			merged[key] = obs
		}
		counts[key]++
	}
	if len(merged) == 0 {
		return 0, nil
	}
	models := make([]dbAccountAttributionModel, 0, len(merged))
	for key, obs := range merged {
		models = append(models, dbAccountAttributionModel{
			AttributionID: uuid.NewString(), IntegrationAccountID: obs.IntegrationAccountID, Region: obs.Region,
			InstanceID: obs.InstanceID, AccountName: obs.AccountName, DatabaseName: obs.DatabaseName,
			ClusterName: obs.ClusterName, Namespace: obs.Namespace, WorkloadKind: obs.WorkloadKind, WorkloadName: obs.WorkloadName,
			Status: domain.DBAccountAttributionStatusCandidate, Source: domain.DBAccountAttributionSourceCooccurrence,
			ObservationCount: counts[key], FirstSeenAt: observedAt, LastSeenAt: observedAt,
		})
	}
	// 冲突时只累加计数并刷新 last_seen_at：status/source/confirmed_* 不回写——
	// 人工确认/拒绝的决定优先于扫描（design §5.5：候选人工确认后生效）。
	err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "integration_account_id"}, {Name: "instance_id"}, {Name: "account_name"}, {Name: "namespace"}, {Name: "workload_kind"}, {Name: "workload_name"}},
		DoUpdates: clause.Assignments(map[string]any{
			"observation_count": gorm.Expr("asset_db_account_attribution.observation_count + EXCLUDED.observation_count"),
			"last_seen_at":      observedAt,
			"database_name":     gorm.Expr("CASE WHEN asset_db_account_attribution.database_name = '' THEN EXCLUDED.database_name ELSE asset_db_account_attribution.database_name END"),
			"updated_at":        observedAt,
		}),
	}).CreateInBatches(&models, dbAccountAttributionBatchSize).Error
	if err != nil {
		return 0, err
	}
	return len(models), nil
}

func (r *DBAccountAttributionRepository) UpsertManual(ctx context.Context, attribution domain.DBAccountAttribution, now time.Time) error {
	if err := r.ready(); err != nil {
		return err
	}
	model := dbAccountAttributionModel{
		AttributionID: attribution.AttributionID, IntegrationAccountID: strings.TrimSpace(attribution.IntegrationAccountID),
		Region: strings.TrimSpace(attribution.Region), InstanceID: strings.TrimSpace(attribution.InstanceID),
		AccountName: strings.TrimSpace(attribution.AccountName), DatabaseName: strings.TrimSpace(attribution.DatabaseName),
		ClusterName: strings.TrimSpace(attribution.ClusterName), Namespace: strings.TrimSpace(attribution.Namespace),
		WorkloadKind: strings.TrimSpace(attribution.WorkloadKind), WorkloadName: strings.TrimSpace(attribution.WorkloadName),
		ApplicationID: strings.TrimSpace(attribution.ApplicationID), IsShared: attribution.IsShared,
		Status: attribution.Status, Source: domain.DBAccountAttributionSourceManual,
		ObservationCount: attribution.ObservationCount,
		FirstSeenAt: now, LastSeenAt: now,
		ConfirmedBy: attribution.ConfirmedBy, ConfirmedAt: attribution.ConfirmedAt, Note: strings.TrimSpace(attribution.Note),
	}
	if model.AttributionID == "" {
		model.AttributionID = uuid.NewString()
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "integration_account_id"}, {Name: "instance_id"}, {Name: "account_name"}, {Name: "namespace"}, {Name: "workload_kind"}, {Name: "workload_name"}},
		DoUpdates: clause.Assignments(map[string]any{
			"status": model.Status, "application_id": model.ApplicationID, "is_shared": model.IsShared,
			"note": model.Note, "confirmed_by": model.ConfirmedBy, "confirmed_at": model.ConfirmedAt,
			"source": model.Source, "updated_at": now,
		}),
	}).Create(&model).Error
}

func (r *DBAccountAttributionRepository) UpdateStatus(ctx context.Context, attributionID, status, operatorID, note string, now time.Time) (bool, error) {
	if err := r.ready(); err != nil {
		return false, err
	}
	// map 更新绕过 GORM hook（部分字段条件写入），故显式维护 updated_at——
	// 与 service_workload_binding 的 ON CONFLICT 分支同一取舍。
	updates := map[string]any{
		"status": status, "note": strings.TrimSpace(note), "updated_at": now,
	}
	if status == domain.DBAccountAttributionStatusConfirmed {
		updates["confirmed_by"] = strings.TrimSpace(operatorID)
		updates["confirmed_at"] = now
	}
	result := r.db.WithContext(ctx).Model(&dbAccountAttributionModel{}).
		Where("attribution_id = ?", strings.TrimSpace(attributionID)).Updates(updates)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func (r *DBAccountAttributionRepository) GetByID(ctx context.Context, attributionID string) (*domain.DBAccountAttribution, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	var row dbAccountAttributionModel
	err := r.db.WithContext(ctx).Where("attribution_id = ?", strings.TrimSpace(attributionID)).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	out := dbAccountAttributionFromModel(row)
	return &out, nil
}

func (r *DBAccountAttributionRepository) List(ctx context.Context, filter domain.DBAccountAttributionFilter) ([]domain.DBAccountAttribution, int64, error) {
	if err := r.ready(); err != nil {
		return nil, 0, err
	}
	query := r.db.WithContext(ctx).Model(&dbAccountAttributionModel{})
	if instanceID := strings.TrimSpace(filter.InstanceID); instanceID != "" {
		query = query.Where("instance_id = ?", instanceID)
	}
	if status := strings.TrimSpace(filter.Status); status != "" {
		query = query.Where("status = ?", status)
	}
	if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where("account_name LIKE ? OR workload_name LIKE ? OR instance_id LIKE ?", like, like, like)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page, pageSize := filter.Page, filter.PageSize
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	var rows []dbAccountAttributionModel
	err := query.Order("last_seen_at DESC, id ASC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	out := make([]domain.DBAccountAttribution, 0, len(rows))
	for _, row := range rows {
		out = append(out, dbAccountAttributionFromModel(row))
	}
	return out, total, nil
}

func dbAccountAttributionFromModel(row dbAccountAttributionModel) domain.DBAccountAttribution {
	return domain.DBAccountAttribution{
		AttributionID: row.AttributionID, IntegrationAccountID: row.IntegrationAccountID, Region: row.Region,
		InstanceID: row.InstanceID, AccountName: row.AccountName, DatabaseName: row.DatabaseName,
		ClusterName: row.ClusterName, Namespace: row.Namespace, WorkloadKind: row.WorkloadKind, WorkloadName: row.WorkloadName,
		ApplicationID: row.ApplicationID, IsShared: row.IsShared, Status: row.Status, Source: row.Source,
		ObservationCount: row.ObservationCount, FirstSeenAt: row.FirstSeenAt, LastSeenAt: row.LastSeenAt,
		ConfirmedBy: row.ConfirmedBy, ConfirmedAt: row.ConfirmedAt, Note: row.Note,
	}
}
