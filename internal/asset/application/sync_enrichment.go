package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/asset/domain"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// runHybridEnrichment 在基础资源 upsert 完成后执行 hybrid 第二阶段增强并回写 labels（契约 §8.2）。
// 增强失败只记入摘要（enrichment_stage_error/failed_types），不影响基础入库结果；
// 租约丢失按批处理中止语义上抛。返回值表示是否发生租约丢失。
func (s *SyncService) runHybridEnrichment(
	ctx context.Context,
	obsActor obsapp.Actor,
	accountID, provider, region, batchID, fencingToken string,
	resources []obsdomain.CloudResource,
	summary *obsapp.CloudSyncSummary,
) bool {
	if s == nil || summary == nil || len(resources) == 0 {
		return false
	}
	if strings.ToLower(strings.TrimSpace(summary.SyncMode)) != obsapp.SyncModeHybrid {
		return false
	}
	result, err := s.discovery.EnrichAllResources(ctx, obsActor, obsapp.AssetFullSyncQuery{
		AccountID: accountID, Provider: provider, Region: region,
	}, resources)
	if err != nil {
		// 增强阶段整体失败：基础资源已入库，按契约记 stage error，摘要保持部分成功语义。
		logger.From(ctx).Warn("hybrid enrichment stage failed", logger.String("region", region), logger.Error(err))
		summary.EnrichmentStageError = "enrichment stage unavailable"
		return false
	}
	if result == nil {
		return false
	}
	// 合并增强摘要字段：计数与失败类型清单是终态摘要的契约不变式组成部分。
	summary.EnrichedCount = result.Summary.EnrichedCount
	summary.EnrichmentFailedTypes = append([]string(nil), result.Summary.EnrichmentFailedTypes...)
	summary.EnrichmentWarnings = append([]string(nil), result.Summary.EnrichmentWarnings...)
	if strings.TrimSpace(result.Summary.EnrichmentStageError) != "" {
		summary.EnrichmentStageError = result.Summary.EnrichmentStageError
	}
	if len(result.Enriched) == 0 {
		return false
	}
	patches := make([]domain.CloudSyncLabelPatch, 0, len(result.Enriched))
	for _, cloud := range result.Enriched {
		cloudType := strings.ToLower(strings.TrimSpace(cloud.Type))
		cloudID := strings.TrimSpace(cloud.ProviderRef)
		if cloudID == "" {
			cloudID = strings.TrimSpace(cloud.ResourceID)
		}
		if cloudType == "" || cloudID == "" || len(cloud.Labels) == 0 {
			continue
		}
		patches = append(patches, domain.CloudSyncLabelPatch{
			CloudResourceKey: domain.CloudResourceKey{
				IntegrationAccountID: accountID, CloudResourceType: cloudType,
				CloudResourceID: cloudID, Region: strings.TrimSpace(cloud.Region),
			},
			Labels: cloud.Labels,
		})
	}
	if len(patches) == 0 {
		return false
	}
	if _, err := s.resources.PatchCloudSyncLabelsBatchWithLease(ctx, patches, batchID, fencingToken); err != nil {
		if err == domain.ErrLeaseLost {
			return true
		}
		logger.From(ctx).Warn("hybrid enrichment label patch failed", logger.String("region", region), logger.Error(err))
		summary.EnrichmentStageError = "enrichment label patch failed"
	}
	return false
}

// failedScopeSummary 为失败 region 生成兜底摘要：终态摘要必须覆盖每个 region，
// 并回填预解析的 project/sync_mode/resource_group 便于定位失败位置，见契约 §5.5。
func failedScopeSummary(region, errMsg string, plannedScopes map[string]obsapp.CloudSyncSummary) obsapp.CloudSyncSummary {
	summary := obsapp.CloudSyncSummary{
		Region:       region,
		FailedScopes: []string{errMsg},
	}
	if planned, ok := plannedScopes[region]; ok {
		summary.ProjectID = planned.ProjectID
		summary.ProjectIDSource = planned.ProjectIDSource
		summary.SyncMode = planned.SyncMode
		summary.ResourceGroupID = planned.ResourceGroupID
		summary.ResourceGroupName = planned.ResourceGroupName
		summary.ResourceGroupSelection = planned.ResourceGroupSelection
	}
	return summary
}
