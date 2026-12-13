package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
)

// 覆盖度缺口聚合扫描（证据完备性 P2-1）：ai_analysis_output.coverage JSONB 的只读提取。
// 汇总走 capped scan（created_at DESC），明细走 SQL jsonb_array_elements DB 侧分页。

// ScanCoverageRows 扫描窗口内非空覆盖度行；limit 由调用方控制（服务层 +1 探测截断）。
func (r *AnalysisOutputRepository) ScanCoverageRows(ctx context.Context, since time.Time, limit int) ([]aiapp.AnalysisOutputCoverageRow, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("ai analysis output repository is not configured")
	}
	if limit <= 0 || limit > 5000 {
		limit = 2000
	}
	var rows []analysisOutputModel
	if err := r.db.WithContext(ctx).
		Select("output_id", "alert_id", "run_type", "coverage", "created_at").
		Where("created_at >= ? AND coverage IS NOT NULL", since.UTC()).
		Order("created_at DESC, id DESC").
		Limit(limit).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]aiapp.AnalysisOutputCoverageRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, aiapp.AnalysisOutputCoverageRow{
			OutputID:  row.OutputID,
			AlertID:   row.AlertID,
			RunType:   row.RunType,
			Coverage:  json.RawMessage(row.Coverage),
			CreatedAt: row.CreatedAt,
		})
	}
	return out, nil
}

// gapOccurrenceRow 是 jsonb_array_elements 展开后的扫描行。
type gapOccurrenceRow struct {
	OutputID   string    `gorm:"column:output_id"`
	AlertID    string    `gorm:"column:alert_id"`
	RunType    string    `gorm:"column:run_type"`
	CreatedAt  time.Time `gorm:"column:created_at"`
	Evidence   string    `gorm:"column:evidence"`
	ItemStatus string    `gorm:"column:item_status"`
	Reason     string    `gorm:"column:reason"`
}

// ListGapOccurrences 按缺口码 DB 侧分页提取明细；total 是同口径总数（供前端分页器）。
func (r *AnalysisOutputRepository) ListGapOccurrences(ctx context.Context, gapCode string, since time.Time, limit, offset int) ([]aiapp.EvidenceGapOccurrence, int64, error) {
	if r == nil || r.db == nil {
		return nil, 0, errors.New("ai analysis output repository is not configured")
	}
	code := strings.TrimSpace(gapCode)
	if code == "" {
		return nil, 0, errors.New("gap code is required")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	base := `FROM ai_analysis_output, jsonb_array_elements(coverage->'items') AS item
		WHERE created_at >= ? AND coverage IS NOT NULL AND item->>'gap_code' = ?`
	var total int64
	if err := r.db.WithContext(ctx).Raw("SELECT COUNT(*) "+base, since.UTC(), code).Scan(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []gapOccurrenceRow
	selectClause := `SELECT output_id, alert_id, run_type, created_at,
		item->>'evidence' AS evidence,
		item->>'status' AS item_status,
		COALESCE(item->>'reason', '') AS reason ` + base + `
		ORDER BY created_at DESC, output_id DESC LIMIT ? OFFSET ?`
	if err := r.db.WithContext(ctx).Raw(selectClause, since.UTC(), code, limit, offset).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]aiapp.EvidenceGapOccurrence, 0, len(rows))
	for _, row := range rows {
		out = append(out, aiapp.EvidenceGapOccurrence{
			OutputID:   row.OutputID,
			AlertID:    row.AlertID,
			RunType:    row.RunType,
			Evidence:   row.Evidence,
			ItemStatus: row.ItemStatus,
			Reason:     row.Reason,
			OccurredAt: row.CreatedAt,
		})
	}
	return out, total, nil
}
