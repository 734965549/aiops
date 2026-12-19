package huawei

// 本文件承载 hybrid 模式的原生增强合并逻辑（批次 H2 从 adapter.go 迁出——
// 该文件已达 800 行硬上限；增强合并是独立职责，迁出符合渐进拆分规则）。

import (
	"context"
	"fmt"
	"strings"

	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

func (a *Adapter) enrichResources(ctx context.Context, cred AKSKCredential, projectID, region string, resources []domain.CloudResource, summary *obsapp.CloudSyncSummary, maxResources int) []domain.CloudResource {
	if a.resources == nil || len(resources) == 0 {
		return nil
	}

	// 按 cloud_resource_type 分组 CES 资源索引。
	byType := make(map[string][]int)
	for i, r := range resources {
		t := strings.ToLower(strings.TrimSpace(r.Type))
		if t == "" {
			continue
		}
		byType[t] = append(byType[t], i)
	}

	enrichedCount := 0
	var enriched []domain.CloudResource
	var failedTypes []string
	var warnings []string
	for _, resType := range supportedCloudResourceTypes {
		indices, ok := byType[resType]
		if !ok || len(indices) == 0 {
			continue
		}
		if err := ctx.Err(); err != nil {
			failedTypes = append(failedTypes, resType)
			break
		}
		// 截断探测已在客户端内部完成：Truncated 表示原生 API 仍有更多资源，
		// 资源组成员可能不在前 maxResources 条中，增强数据可能不完整，记 warning，见 §13.1。
		// N4b：增强是对已发现资源的详情查找而非发现口径——不应用 EP 过滤（传空）：
		// CES 发现若已按 EP 过滤，其原生对应必在同 EP；此处过滤只会丢匹配键无收益。
		result, err := a.resources.ListTypeResources(ctx, cred, projectID, region, resType, maxResources, "")
		if err != nil {
			failedTypes = append(failedTypes, resType)
			logger.From(ctx).Warn("huawei hybrid enrichment failed",
				logger.String("region", region),
				logger.String("resource_type", resType),
				logger.String("error_code", string(apperr.CodeOf(err))),
			)
			continue
		}
		warnings = append(warnings, result.Warnings...)
		native := result.Resources
		truncated := result.Truncated
		if truncated {
			warnings = append(warnings, fmt.Sprintf("%s.truncated", resType))
		}
		// 构建 ProviderRef -> 原生 CloudResource 映射。
		nativeMap := make(map[string]domain.CloudResource, len(native))
		for _, n := range native {
			if ref := strings.TrimSpace(n.ProviderRef); ref != "" {
				nativeMap[ref] = n
			}
			// H1：EVS 的 CES disk_name 真实格式非卷显示名，
			// 注册真实格式别名键使 hybrid 增强可命中。
			if resType == "evs" {
				for _, alias := range evsNativeAliasKeys(n) {
					if _, exists := nativeMap[alias]; !exists {
						nativeMap[alias] = n
					}
				}
			}
		}
		// 合并 labels，不覆盖已有 CES label；统计每类型 candidate/matched/unmatched。
		matched := 0
		// 批次 X12/X13：EVS 未命中抽样——配对输出（活体验收五轮建议）：
		// 每条 unmatched ProviderRef 直接标注同 serverID 是否存在原生键——
		// absent=服务器已删除/移出的 CES 残留维度（无法增强的预期行为）；
		// present=服务器在原生的盘却未命中，属真实匹配缺陷需追。
		nativeServerIDs := map[string]struct{}{}
		// 批次 X14：SERVER_PRESENT 深档——按 server 统计原生卷 device 持有率（dev=x/y）。
		// x=0 证实「attachments 空/缺 device → 格式 A 别名无法生成」假设（活体验收六轮线索）。
		nativeDevStats := map[string][2]int{} // serverID -> [withDevice, total]
		if resType == "evs" {
			for _, n := range native {
				sid := strings.TrimSpace(n.Labels["attached_to"])
				if sid == "" {
					continue
				}
				nativeServerIDs[sid] = struct{}{}
				st := nativeDevStats[sid]
				st[1]++
				if strings.TrimSpace(n.Labels["device"]) != "" {
					st[0]++
				}
				nativeDevStats[sid] = st
			}
		}
		unmatchedSamples := make([]string, 0, 3)
		// 批次 X15：分桶+聚合——固定前 3 采样使 SERVER_PRESENT 永不浮现（七轮实测证实）。
		// absent/present 计数全量聚合，present 样本独立桶并带 dev=x/y。
		presentCount, absentCount := 0, 0
		presentSamples := make([]string, 0, 3)
		for _, idx := range indices {
			ces := &resources[idx]
			n, ok := nativeMap[strings.TrimSpace(ces.ProviderRef)]
			if !ok {
				if resType == "evs" {
					ref := strings.TrimSpace(ces.ProviderRef)
					present := false
					if cut := strings.LastIndex(ref, "-"); cut > 0 {
						_, present = nativeServerIDs[ref[:cut]]
					}
					if present {
						presentCount++
						if len(presentSamples) < 3 {
							st := nativeDevStats[ref[:strings.LastIndex(ref, "-")]]
							presentSamples = append(presentSamples, fmt.Sprintf("%s[dev=%d/%d]", ref, st[0], st[1]))
						}
					} else {
						absentCount++
						if len(unmatchedSamples) < 3 {
							unmatchedSamples = append(unmatchedSamples, ref+"[server_absent]")
						}
					}
				}
				continue
			}
			matched++
			if ces.Labels == nil {
				ces.Labels = map[string]string{}
			}
			changed := false
			for k, v := range n.Labels {
				k = strings.TrimSpace(k)
				v = strings.TrimSpace(v)
				if k == "" || v == "" {
					continue
				}
				if _, exists := ces.Labels[k]; !exists {
					ces.Labels[k] = v
					changed = true
				}
			}
			if changed {
				enrichedCount++
				enriched = append(enriched, resources[idx])
			}
		}
		statFields := []logger.Field{
			logger.String("region", region),
			logger.String("resource_type", resType),
			logger.Int("candidates", len(native)),
			logger.Int("ces_count", len(indices)),
			logger.Int("matched", matched),
			logger.Int("unmatched", len(indices)-matched),
			logger.Bool("truncated", truncated),
		}
		if resType == "evs" && (presentCount+absentCount) > 0 {
			statFields = append(statFields,
				logger.Int("server_present_count", presentCount),
				logger.Int("server_absent_count", absentCount))
			if len(presentSamples) > 0 {
				statFields = append(statFields, logger.String("present_samples", strings.Join(presentSamples, "|")))
			}
		}
		if len(unmatchedSamples) > 0 {
			statFields = append(statFields, logger.String("unmatched_samples", strings.Join(unmatchedSamples, "|")))
			// 对照样本：已注册的原生别名键前 3 个（含 /dev/ 归一化后形态）。
			aliasSamples := make([]string, 0, 3)
			for key := range nativeMap {
				if strings.Contains(key, "-volume-") || strings.Count(key, "-") >= 2 {
					aliasSamples = append(aliasSamples, key)
				}
				if len(aliasSamples) >= 3 {
					break
				}
			}
			if len(aliasSamples) > 0 {
				statFields = append(statFields, logger.String("native_key_samples", strings.Join(aliasSamples, "|")))
			}
		}
		logger.From(ctx).Warn("huawei hybrid enrichment stats", statFields...)
	}

	summary.EnrichedCount = enrichedCount
	summary.EnrichmentFailedCount = len(failedTypes)
	if len(failedTypes) > 0 {
		summary.EnrichmentFailedTypes = failedTypes
	}
	if len(warnings) > 0 {
		summary.EnrichmentWarnings = warnings
	}
	summary.EnrichmentStatus = enrichmentStatusFromSummary(summary)
	return enriched
}

func enrichmentStatusFromSummary(summary *obsapp.CloudSyncSummary) string {
	if summary == nil {
		return ""
	}
	if strings.TrimSpace(summary.EnrichmentStageError) != "" {
		return "failed"
	}
	if summary.EnrichmentFailedCount > 0 {
		return "partial"
	}
	if len(summary.EnrichmentWarnings) > 0 {
		return "warning"
	}
	return "success"
}
