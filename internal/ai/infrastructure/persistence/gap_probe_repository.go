package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/pkg/database"
	"gorm.io/gorm"
)

type gapProbeResultModel struct {
	database.BaseModel
	ProbeResultID string    `gorm:"column:probe_result_id;type:varchar(36);uniqueIndex;not null"`
	ProbeType     string    `gorm:"column:probe_type;type:varchar(64);not null;uniqueIndex:uk_ai_gap_probe_target,priority:1"`
	TargetKey     string    `gorm:"column:target_key;type:varchar(512);not null;uniqueIndex:uk_ai_gap_probe_target,priority:2"`
	GapCode       string    `gorm:"column:gap_code;type:varchar(64);not null;default:''"`
	Status        string    `gorm:"column:status;type:varchar(16);not null"`
	Detail        []byte    `gorm:"column:detail;type:jsonb"`
	ProbedAt      time.Time `gorm:"column:probed_at;not null"`
}

func (gapProbeResultModel) TableName() string { return "ai_gap_probe_result" }

// GapProbeResultRepository 探测结果 GORM 仓储（证据完备性 P2-1）。
type GapProbeResultRepository struct {
	db *gorm.DB
}

func NewGapProbeResultRepository(db *gorm.DB) *GapProbeResultRepository {
	return &GapProbeResultRepository{db: db}
}

func (r *GapProbeResultRepository) Upsert(ctx context.Context, result *domain.GapProbeResult) error {
	if r == nil || r.db == nil {
		return errors.New("gap probe repository is not configured")
	}
	if result == nil {
		return errors.New("gap probe result is nil")
	}
	var detail []byte
	if len(result.Detail) > 0 {
		detail = result.Detail
	}
	now := time.Now().UTC()
	values := map[string]interface{}{
		"probe_result_id": result.ProbeResultID,
		"probe_type":      strings.TrimSpace(result.ProbeType),
		"target_key":      strings.TrimSpace(result.TargetKey),
		"gap_code":        strings.TrimSpace(result.GapCode),
		"status":          strings.TrimSpace(result.Status),
		"detail":          detail,
		"probed_at":       result.ProbedAt.UTC(),
		"updated_at":      now,
	}
	// upsert 语义用 OnConflict 表达；created_at 仅首次写入，updated_at 由应用层显式维护。
	// 这里没有走 BaseModel hook 的 Save——upsert 需要冲突子句，updated_at 在 values 里显式赋值。
	var existing gapProbeResultModel
	err := r.db.WithContext(ctx).
		Where("probe_type = ? AND target_key = ?", values["probe_type"], values["target_key"]).
		First(&existing).Error
	switch {
	case err == nil:
		updates := map[string]interface{}{
			"gap_code":   values["gap_code"],
			"status":     values["status"],
			"detail":     values["detail"],
			"probed_at":  values["probed_at"],
			"updated_at": now,
		}
		return r.db.WithContext(ctx).Model(&gapProbeResultModel{}).
			Where("id = ?", existing.ID).Updates(updates).Error
	case errors.Is(err, gorm.ErrRecordNotFound):
		m := gapProbeResultModel{
			ProbeResultID: result.ProbeResultID,
			ProbeType:     values["probe_type"].(string),
			TargetKey:     values["target_key"].(string),
			GapCode:       values["gap_code"].(string),
			Status:        values["status"].(string),
			Detail:        detail,
			ProbedAt:      result.ProbedAt.UTC(),
		}
		return r.db.WithContext(ctx).Create(&m).Error
	default:
		return err
	}
}

// DeleteExcept 移除 probe_type 下不在 keepTargetKeys 内的行。
// 目标枚举结果变化（如 RDS 探测仅保留 PostgreSQL 引擎、集群下线）后，v1 不留历史的探测表不能留存陈旧目标。
func (r *GapProbeResultRepository) DeleteExcept(ctx context.Context, probeType string, keepTargetKeys []string) error {
	if r == nil || r.db == nil {
		return errors.New("gap probe repository is not configured")
	}
	probeType = strings.TrimSpace(probeType)
	if probeType == "" {
		return errors.New("gap probe probe_type is empty")
	}
	query := r.db.WithContext(ctx).Where("probe_type = ?", probeType)
	keys := make([]string, 0, len(keepTargetKeys))
	seen := map[string]bool{}
	for _, key := range keepTargetKeys {
		key = strings.TrimSpace(key)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
	}
	if len(keys) > 0 {
		query = query.Where("target_key NOT IN ?", keys)
	}
	return query.Delete(&gapProbeResultModel{}).Error
}

func (r *GapProbeResultRepository) ListLatest(ctx context.Context) ([]domain.GapProbeResult, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("gap probe repository is not configured")
	}
	var rows []gapProbeResultModel
	if err := r.db.WithContext(ctx).Order("probe_type ASC, target_key ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.GapProbeResult, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.GapProbeResult{
			ProbeResultID: row.ProbeResultID,
			ProbeType:     row.ProbeType,
			TargetKey:     row.TargetKey,
			GapCode:       row.GapCode,
			Status:        row.Status,
			Detail:        json.RawMessage(row.Detail),
			ProbedAt:      row.ProbedAt,
			CreatedAt:     row.CreatedAt,
			UpdatedAt:     row.UpdatedAt,
		})
	}
	return out, nil
}
