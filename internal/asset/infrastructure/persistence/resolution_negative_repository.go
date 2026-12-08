// Package persistence 用 GORM 实现解析负样本仓储，映射 asset_resolution_negative_sample 表（批次 W9a）。
package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type resolutionNegativeModel struct {
	database.BaseModel
	SampleID             string    `gorm:"column:sample_id;type:varchar(36);uniqueIndex;not null"`
	Kind                 string    `gorm:"column:kind;type:varchar(32);not null"`
	ReasonCode           string    `gorm:"column:reason_code;type:varchar(64);not null"`
	ObservedKey          string    `gorm:"column:observed_key;type:varchar(255);not null;default:''"`
	IntegrationAccountID string    `gorm:"column:integration_account_id;type:varchar(36);not null;default:''"`
	Region               string    `gorm:"column:region;type:varchar(64);not null;default:''"`
	CloudResourceID      string    `gorm:"column:cloud_resource_id;type:varchar(128);not null;default:''"`
	Detail               string    `gorm:"column:detail;type:varchar(512);not null;default:''"`
	LastEvidenceID       string    `gorm:"column:last_evidence_id;type:varchar(36);not null;default:''"`
	OccurrenceCount      int       `gorm:"column:occurrence_count;not null;default:1"`
	FirstSeenAt          time.Time `gorm:"column:first_seen_at;not null"`
	LastSeenAt           time.Time `gorm:"column:last_seen_at;not null"`
}

func (resolutionNegativeModel) TableName() string { return "asset_resolution_negative_sample" }

// ResolutionNegativeRepository GORM 仓储。
type ResolutionNegativeRepository struct {
	db *gorm.DB
}

func NewResolutionNegativeRepository(db *gorm.DB) *ResolutionNegativeRepository {
	return &ResolutionNegativeRepository{db: db}
}

// Upsert 原子递增语义：同键（kind/reason/observed_key/cloud_resource_id）冲突时
// occurrence_count = occurrence_count + 1 并刷新 last_seen/last_evidence。
// 用 GORM clause.OnConflict 表达（非原生 Exec）；计数列的原子递增必须数据库侧完成，
// 读改写会丢并发计数——这是统计聚合表的正当例外，updated_at 由 EXCLUDED 显式维护。
func (r *ResolutionNegativeRepository) Upsert(ctx context.Context, sample *domain.ResolutionNegativeSample) error {
	if r == nil || r.db == nil {
		return errors.New("resolution negative repository is not configured")
	}
	if err := sample.Validate(); err != nil {
		return err
	}
	now := sample.LastSeenAt
	if now.IsZero() {
		now = sample.FirstSeenAt
	}
	m := resolutionNegativeModel{
		SampleID:             sample.SampleID,
		Kind:                 sample.Kind,
		ReasonCode:           sample.ReasonCode,
		ObservedKey:          strings.TrimSpace(sample.ObservedKey),
		IntegrationAccountID: sample.IntegrationAccountID,
		Region:               sample.Region,
		CloudResourceID:      sample.CloudResourceID,
		Detail:               sample.Detail,
		LastEvidenceID:       sample.LastEvidenceID,
		OccurrenceCount:      1,
		FirstSeenAt:          sample.FirstSeenAt,
		LastSeenAt:           now,
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "kind"}, {Name: "reason_code"}, {Name: "observed_key"}, {Name: "cloud_resource_id"},
		},
		DoUpdates: clause.Assignments(map[string]any{
			"occurrence_count":  gorm.Expr("asset_resolution_negative_sample.occurrence_count + 1"),
			"last_seen_at":      gorm.Expr("EXCLUDED.last_seen_at"),
			"last_evidence_id":  gorm.Expr("EXCLUDED.last_evidence_id"),
			"updated_at":        gorm.Expr("EXCLUDED.updated_at"),
		}),
	}).Create(&m).Error
}

func (r *ResolutionNegativeRepository) List(ctx context.Context, filter domain.ResolutionNegativeFilter) ([]domain.ResolutionNegativeSample, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("resolution negative repository is not configured")
	}
	var rows []resolutionNegativeModel
	q := r.applyFilter(r.db.WithContext(ctx), filter)
	if err := q.Order("last_seen_at DESC").Limit(filter.Limit).Offset(filter.Offset).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.ResolutionNegativeSample, 0, len(rows))
	for i := range rows {
		out = append(out, *toResolutionNegativeDomain(&rows[i]))
	}
	return out, nil
}

func (r *ResolutionNegativeRepository) Count(ctx context.Context, filter domain.ResolutionNegativeFilter) (int64, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("resolution negative repository is not configured")
	}
	var n int64
	q := r.applyFilter(r.db.WithContext(ctx).Model(&resolutionNegativeModel{}), filter)
	if err := q.Count(&n).Error; err != nil {
		return 0, err
	}
	return n, nil
}

func (r *ResolutionNegativeRepository) Stats(ctx context.Context, kind string) (*domain.ResolutionNegativeStats, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("resolution negative repository is not configured")
	}
	type aggRow struct {
		ReasonCode  string `gorm:"column:reason_code"`
		Samples     int    `gorm:"column:samples"`
		Occurrences int    `gorm:"column:occurrences"`
	}
	q := r.db.WithContext(ctx).Model(&resolutionNegativeModel{}).
		Select("reason_code, COUNT(*) AS samples, COALESCE(SUM(occurrence_count), 0) AS occurrences").
		Group("reason_code")
	if strings.TrimSpace(kind) != "" {
		q = q.Where("kind = ?", strings.TrimSpace(kind))
	}
	var rows []aggRow
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}
	stats := &domain.ResolutionNegativeStats{ByReason: make([]domain.ResolutionNegativeReasonCount, 0, len(rows))}
	for _, row := range rows {
		stats.ByReason = append(stats.ByReason, domain.ResolutionNegativeReasonCount{
			ReasonCode: row.ReasonCode, Samples: row.Samples, Occurrences: row.Occurrences,
		})
		stats.TotalSamples += row.Samples
		stats.TotalOccurrences += row.Occurrences
	}
	return stats, nil
}

func (r *ResolutionNegativeRepository) applyFilter(q *gorm.DB, filter domain.ResolutionNegativeFilter) *gorm.DB {
	if kind := strings.TrimSpace(filter.Kind); kind != "" {
		q = q.Where("kind = ?", kind)
	}
	if reason := strings.TrimSpace(filter.ReasonCode); reason != "" {
		q = q.Where("reason_code = ?", reason)
	}
	return q
}

func toResolutionNegativeDomain(m *resolutionNegativeModel) *domain.ResolutionNegativeSample {
	return &domain.ResolutionNegativeSample{
		SampleID: m.SampleID, Kind: m.Kind, ReasonCode: m.ReasonCode,
		ObservedKey: m.ObservedKey, IntegrationAccountID: m.IntegrationAccountID,
		Region: m.Region, CloudResourceID: m.CloudResourceID,
		Detail: m.Detail, LastEvidenceID: m.LastEvidenceID, OccurrenceCount: m.OccurrenceCount,
		FirstSeenAt: m.FirstSeenAt, LastSeenAt: m.LastSeenAt,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}
