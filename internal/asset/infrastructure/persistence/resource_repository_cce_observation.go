package persistence

import (
	"context"
	"errors"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"gorm.io/gorm/clause"
)

// UpsertCCEObservedWorkloads 批量幂等写入 CCE 观测自动登记的工作负载服务资源。
// ON CONFLICT 目标对齐 0131 部分唯一索引
// (integration_account_id, cloud_resource_type, cloud_resource_id, region)
// WHERE source = 'cce_observation' AND cloud_resource_id <> ”。
// 冲突时只更新观测派生字段，保留 resource_id/created_at/source。
// 注意：本方法通过 GORM Create + OnConflict 写入，created_at/updated_at 由本方法显式赋值。
func (r *ResourceRepository) UpsertCCEObservedWorkloads(ctx context.Context, resources []*domain.Resource) (int, error) {
	if r == nil || r.db == nil {
		return 0, errors.New("asset resource repository is not configured")
	}
	if len(resources) == 0 {
		return 0, nil
	}
	now := time.Now().UTC()
	rows := make([]resourceModel, 0, len(resources))
	for _, res := range resources {
		if res == nil {
			continue
		}
		m := toResourceModel(res)
		m.CreatedAt = now
		m.UpdatedAt = now
		rows = append(rows, m)
	}
	if len(rows) == 0 {
		return 0, nil
	}
	err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "integration_account_id"}, {Name: "cloud_resource_type"},
			{Name: "cloud_resource_id"}, {Name: "region"},
		},
		TargetWhere: clause.Where{Exprs: []clause.Expression{
			clause.Expr{SQL: "source = 'cce_observation' AND cloud_resource_id <> ''"},
		}},
		DoUpdates: clause.AssignmentColumns([]string{
			"application_id", "name", "resource_type", "namespace", "labels", "private_ip",
			"sync_status", "last_synced_at", "verified", "verification_source", "verified_at",
			"trust_level", "updated_at",
		}),
	}).Create(&rows).Error
	if err != nil {
		return 0, err
	}
	return len(rows), nil
}
