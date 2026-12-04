package application

import (
	"context"

	"github.com/734965549/aiops/internal/asset/domain"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/pkg/logger"
)

// 同步批次生命周期审计（ops/cloud-observability-contract.md §5.5）：
//   - sync_started：TriggerSync 创建 running 批次后即时写入，记录触发事实；
//   - sync_finished：批次落终态后写入，flat 兼容字段之外嵌入完整嵌套 summary/scopes；
//   - sync_reaped：崩溃批次被回收时写入，actor 取原批次 triggered_by 还原操作者，
//     不归因到当次请求用户或后台 reaper 进程。

// buildAssetSyncStartedPayload 构造 sync_started 审计载荷。
func buildAssetSyncStartedPayload(accountID, provider string, regions []string, batch *domain.SyncBatch) map[string]any {
	return map[string]any{
		"account_id":   accountID,
		"provider":     provider,
		"regions":      append([]string(nil), regions...),
		"triggered_by": batch.TriggeredBy,
		"started_at":   batch.StartedAt.Unix(),
		"result":       "success",
	}
}

// buildAssetSyncFinishedPayload 构造 sync_finished 审计载荷：
// 在原 flat 聚合字段基础上嵌入与批次行 summary 一致的嵌套 summary/scopes，
// 审计读者无需回查批次表即可还原完整同步对账口径。
func buildAssetSyncFinishedPayload(accountID, provider string, regions []string, batch *domain.SyncBatch, summaries []obsapp.CloudSyncSummary, summaryDTO *SyncBatchSummaryDTO) map[string]any {
	payload := map[string]any{
		"account_id": accountID, "provider": provider, "status": batch.Status,
		"regions":       append([]string(nil), regions...),
		"created_count": batch.CreatedCount, "updated_count": batch.UpdatedCount,
		"stale_count": batch.StaleCount, "failed_count": batch.FailedCount,
	}
	if summaryDTO != nil {
		payload["summary"] = summaryDTO
	}
	if len(summaries) == 0 {
		return payload
	}
	payload["sync_mode"] = firstSummaryString(summaries, func(s obsapp.CloudSyncSummary) string { return s.SyncMode })
	payload["resource_group"] = firstSummaryString(summaries, func(s obsapp.CloudSyncSummary) string { return s.ResourceGroupName })
	payload["resource_group_id"] = firstSummaryString(summaries, func(s obsapp.CloudSyncSummary) string { return s.ResourceGroupID })
	payload["projects"] = uniqueSummaryStrings(summaries, func(s obsapp.CloudSyncSummary) string { return s.ProjectID })
	payload["ces_total"] = sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.CESTotal })
	payload["discovered_count"] = sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.Discovered })
	payload["unknown_namespace_count"] = sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.UnknownNamespaceCount })
	payload["invalid_resource_count"] = sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.InvalidResourceCount })
	payload["max_resources_reached"] = anySummaryBool(summaries, func(s obsapp.CloudSyncSummary) bool { return s.MaxResourcesReached })
	return payload
}

// recordSyncStarted 在 running 批次创建成功后即时写 sync_started 审计（best-effort）。
func (s *SyncService) recordSyncStarted(ctx context.Context, accountID, provider string, regions []string, batch *domain.SyncBatch) {
	if err := s.audit.Record(ctx, AuditRecord{
		ResourceType: "asset_sync_batch",
		ResourceID:   batch.BatchID,
		Action:       AuditAssetSyncStarted,
		UserID:       batch.TriggeredBy,
		Payload:      buildAssetSyncStartedPayload(accountID, provider, regions, batch),
	}); err != nil {
		logger.From(ctx).Warn("record sync started audit failed", logger.String("batch_id", batch.BatchID), logger.Error(err))
	}
}

// recordSyncFinished 在批次落终态后写 sync_finished 审计（best-effort）。
func (s *SyncService) recordSyncFinished(ctx context.Context, actorUserID, accountID, provider string, regions []string, batch *domain.SyncBatch, summaries []obsapp.CloudSyncSummary, summaryDTO *SyncBatchSummaryDTO) {
	if err := s.audit.Record(ctx, AuditRecord{
		ResourceType: "asset_sync_batch",
		ResourceID:   batch.BatchID,
		Action:       AuditAssetSyncFinished,
		UserID:       actorUserID,
		Payload:      buildAssetSyncFinishedPayload(accountID, provider, regions, batch, summaries, summaryDTO),
	}); err != nil {
		logger.From(ctx).Warn("record sync finished audit failed", logger.String("batch_id", batch.BatchID), logger.Error(err))
	}
}

// recordSyncReaped 为每个被 reap 的崩溃批次写 sync_reaped 审计（best-effort）。
// actor 取原批次 triggered_by 还原操作者；triggered_by 为空（migration 0033 前的历史批次）时
// actor 留空，不回退到当次请求用户或 reaper 进程，避免错误归因。
func (s *SyncService) recordSyncReaped(ctx context.Context, reaped []domain.ReapedSyncBatch) {
	for _, item := range reaped {
		if err := s.audit.Record(ctx, AuditRecord{
			ResourceType: "asset_sync_batch",
			ResourceID:   item.BatchID,
			Action:       AuditAssetSyncReaped,
			UserID:       item.TriggeredBy,
			Payload: map[string]any{
				"account_id":   item.IntegrationAccountID,
				"triggered_by": item.TriggeredBy,
				"result":       "success",
			},
		}); err != nil {
			logger.From(ctx).Warn("record sync reaped audit failed", logger.String("batch_id", item.BatchID), logger.Error(err))
		}
	}
}
