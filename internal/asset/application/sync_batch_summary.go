package application

import (
	"encoding/json"
	"strings"

	obsapp "github.com/734965549/aiops/internal/observability/application"
)

// 批次摘要纯映射族：provider CloudSyncSummary -> 持久化/API 用 SyncBatchSummaryDTO。
// 抽离自 sync_service.go（N3 type_results 贯通时触发 800 行硬顶），
// 只含无副作用的聚合/转换/序列化函数；契约字段语义见
// ops/cloud-observability-contract.md §5.5 与 ops/huawei-ces-sync-contract.md §15.3。

func firstSummaryString(summaries []obsapp.CloudSyncSummary, pick func(obsapp.CloudSyncSummary) string) string {
	for _, s := range summaries {
		if v := strings.TrimSpace(pick(s)); v != "" {
			return v
		}
	}
	return ""
}

func uniqueSummaryStrings(summaries []obsapp.CloudSyncSummary, pick func(obsapp.CloudSyncSummary) string) []string {
	seen := map[string]struct{}{}
	out := []string{}
	for _, s := range summaries {
		v := strings.TrimSpace(pick(s))
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func sumSummaryInt(summaries []obsapp.CloudSyncSummary, pick func(obsapp.CloudSyncSummary) int) int {
	total := 0
	for _, s := range summaries {
		total += pick(s)
	}
	return total
}

func anySummaryBool(summaries []obsapp.CloudSyncSummary, pick func(obsapp.CloudSyncSummary) bool) bool {
	for _, s := range summaries {
		if pick(s) {
			return true
		}
	}
	return false
}

func buildSyncBatchSummaryDTO(summaries []obsapp.CloudSyncSummary) *SyncBatchSummaryDTO {
	if len(summaries) == 0 {
		return nil
	}
	dto := &SyncBatchSummaryDTO{
		SyncMode:                firstSummaryString(summaries, func(s obsapp.CloudSyncSummary) string { return s.SyncMode }),
		ResourceGroupName:       firstSummaryString(summaries, func(s obsapp.CloudSyncSummary) string { return s.ResourceGroupName }),
		ResourceGroupID:         firstSummaryString(summaries, func(s obsapp.CloudSyncSummary) string { return s.ResourceGroupID }),
		Projects:                uniqueSummaryStrings(summaries, func(s obsapp.CloudSyncSummary) string { return s.ProjectID }),
		Regions:                 uniqueSummaryStrings(summaries, func(s obsapp.CloudSyncSummary) string { return s.Region }),
		CESTotal:                sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.CESTotal }),
		RawFetchedCount:         sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.RawFetchedCount }),
		MappedCount:             sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.MappedCount }),
		UniqueDiscoveredCount:   sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.UniqueDiscoveredCount }),
		PersistedCount:          sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.PersistedCount }),
		DuplicateCount:          sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.DuplicateCount }),
		PersistFailedCount:      sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.PersistFailedCount }),
		DiscoveredCount:         sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.Discovered }),
		FailedScopes:            uniqueSummaryStringSlices(summaries, func(s obsapp.CloudSyncSummary) []string { return s.FailedScopes }),
		EnrichedCount:           sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.EnrichedCount }),
		EnrichmentFailedTypes:   uniqueSummaryStringSlices(summaries, func(s obsapp.CloudSyncSummary) []string { return s.EnrichmentFailedTypes }),
		EnrichmentWarnings:      uniqueSummaryStringSlices(summaries, func(s obsapp.CloudSyncSummary) []string { return s.EnrichmentWarnings }),
		EnrichmentStageError:    firstSummaryString(summaries, func(s obsapp.CloudSyncSummary) string { return s.EnrichmentStageError }),
		WritebackFailedCount:    sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.WritebackFailedCount }),
		UnknownNamespaceCount:   sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.UnknownNamespaceCount }),
		InvalidResourceCount:    sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.InvalidResourceCount }),
		MaxResourcesReached:     anySummaryBool(summaries, func(s obsapp.CloudSyncSummary) bool { return s.MaxResourcesReached }),
		ProductNamesEmpty:       anySummaryBool(summaries, func(s obsapp.CloudSyncSummary) bool { return s.ProductNamesEmpty }),
		QueryFailedTypes:        uniqueSummaryStringSlices(summaries, func(s obsapp.CloudSyncSummary) []string { return s.QueryFailedTypes }),
		ConversionFailedTypes:   uniqueSummaryStringSlices(summaries, func(s obsapp.CloudSyncSummary) []string { return s.ConversionFailedTypes }),
		ResourceGroupCount:      sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.ResourceGroupCount }),
		DimensionGroupCount:     sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.DimensionGroupCount }),
		GroupCoverageMismatches: uniqueSummaryStringSlices(summaries, func(s obsapp.CloudSyncSummary) []string { return s.GroupCoverageMismatches }),
		ScopeIncomplete:         anySummaryBool(summaries, func(s obsapp.CloudSyncSummary) bool { return s.ScopeIncomplete }),
	}
	// completed_count 等于 persisted_count（summary 汇总口径），见契约 §5.5。
	dto.CompletedCount = dto.PersistedCount
	// enrichment_failed_count 必须等于去重后的 enrichment_failed_types 长度，见契约 §13.1 不变式。
	dto.EnrichmentFailedCount = len(dto.EnrichmentFailedTypes)
	dto.Scopes = buildSyncBatchScopeSummaries(summaries)
	if dto.ProductNamesEmpty {
		dto.PartialReason = appendReason(dto.PartialReason, "product_names_empty=true")
	}
	if dto.MaxResourcesReached {
		dto.PartialReason = appendReason(dto.PartialReason, "max_resources_reached=true")
	}
	if len(dto.QueryFailedTypes) > 0 {
		dto.PartialReason = appendReason(dto.PartialReason, "query_failed_types="+strings.Join(dto.QueryFailedTypes, ","))
	}
	if len(dto.ConversionFailedTypes) > 0 {
		dto.PartialReason = appendReason(dto.PartialReason, "conversion_failed_types="+strings.Join(dto.ConversionFailedTypes, ","))
	}
	return dto
}

// buildSyncBatchScopeSummaries 把逐 region 的 provider 摘要转成 summary.scopes[] 明细，
// 见 ops/huawei-ces-sync-contract.md §15.3。同一 scope 的多条摘要按
// region/project/group 归并，避免同一 scope 出现多行导致前端 scope key 冲突。
func buildSyncBatchScopeSummaries(summaries []obsapp.CloudSyncSummary) []SyncBatchScopeSummaryDTO {
	out := make([]SyncBatchScopeSummaryDTO, 0, len(summaries))
	index := make(map[string]int, len(summaries))
	for _, s := range summaries {
		key := strings.Join([]string{
			strings.TrimSpace(s.Region),
			strings.TrimSpace(s.ProjectID),
			strings.TrimSpace(s.ResourceGroupID),
			strings.TrimSpace(s.ResourceGroupName),
		}, "|")
		if pos, ok := index[key]; ok {
			mergeSyncBatchScopeSummary(&out[pos], s)
			continue
		}
		index[key] = len(out)
		out = append(out, scopeSummaryFromProvider(s))
	}
	return out
}

// scopeSummaryFromProvider 把单条 provider 摘要转成 scope 明细。
func scopeSummaryFromProvider(s obsapp.CloudSyncSummary) SyncBatchScopeSummaryDTO {
	return SyncBatchScopeSummaryDTO{
		Region:                  s.Region,
		ProjectID:               s.ProjectID,
		SyncMode:                s.SyncMode,
		ResourceGroupID:         s.ResourceGroupID,
		ResourceGroupName:       s.ResourceGroupName,
		ResourceGroupSelection:  s.ResourceGroupSelection,
		CESTotal:                s.CESTotal,
		RawFetchedCount:         s.RawFetchedCount,
		MappedCount:             s.MappedCount,
		UniqueDiscoveredCount:   s.UniqueDiscoveredCount,
		PersistedCount:          s.PersistedCount,
		DuplicateCount:          s.DuplicateCount,
		PersistFailedCount:      s.PersistFailedCount,
		DiscoveredCount:         s.Discovered,
		FailedScopes:            append([]string(nil), s.FailedScopes...),
		SuccessfulTypes:         append([]string(nil), s.SuccessfulTypes...),
		QueryFailedTypes:        append([]string(nil), s.QueryFailedTypes...),
		ConversionFailedTypes:   append([]string(nil), s.ConversionFailedTypes...),
		UnknownNamespaceCount:   s.UnknownNamespaceCount,
		InvalidResourceCount:    s.InvalidResourceCount,
		EnrichedCount:           s.EnrichedCount,
		EnrichmentFailedCount:   s.EnrichmentFailedCount,
		EnrichmentFailedTypes:   append([]string(nil), s.EnrichmentFailedTypes...),
		EnrichmentWarnings:      append([]string(nil), s.EnrichmentWarnings...),
		EnrichmentStageError:    s.EnrichmentStageError,
		WritebackFailedCount:    s.WritebackFailedCount,
		MaxResourcesReached:     s.MaxResourcesReached,
		ProductNamesEmpty:       s.ProductNamesEmpty,
		ResourceGroupCount:      s.ResourceGroupCount,
		DimensionGroupCount:     s.DimensionGroupCount,
		GroupCoverageMismatches: append([]string(nil), s.GroupCoverageMismatches...),
		ScopeIncomplete:         s.ScopeIncomplete,
		TypeResults:             append([]obsapp.CloudSyncTypeResult(nil), s.TypeResults...),
	}
}

// mergeSyncBatchScopeSummary 把同 scope 的后续摘要合并进已有明细。
func mergeSyncBatchScopeSummary(dst *SyncBatchScopeSummaryDTO, s obsapp.CloudSyncSummary) {
	dst.CESTotal += s.CESTotal
	dst.RawFetchedCount += s.RawFetchedCount
	dst.MappedCount += s.MappedCount
	dst.UniqueDiscoveredCount += s.UniqueDiscoveredCount
	dst.PersistedCount += s.PersistedCount
	dst.DuplicateCount += s.DuplicateCount
	dst.PersistFailedCount += s.PersistFailedCount
	dst.DiscoveredCount += s.Discovered
	dst.FailedScopes = append(dst.FailedScopes, s.FailedScopes...)
	dst.SuccessfulTypes = appendUniqueStrings(dst.SuccessfulTypes, s.SuccessfulTypes...)
	dst.QueryFailedTypes = appendUniqueStrings(dst.QueryFailedTypes, s.QueryFailedTypes...)
	dst.ConversionFailedTypes = appendUniqueStrings(dst.ConversionFailedTypes, s.ConversionFailedTypes...)
	dst.UnknownNamespaceCount += s.UnknownNamespaceCount
	dst.InvalidResourceCount += s.InvalidResourceCount
	dst.EnrichedCount += s.EnrichedCount
	dst.EnrichmentFailedTypes = appendUniqueStrings(dst.EnrichmentFailedTypes, s.EnrichmentFailedTypes...)
	dst.EnrichmentWarnings = appendUniqueStrings(dst.EnrichmentWarnings, s.EnrichmentWarnings...)
	if dst.EnrichmentStageError == "" {
		dst.EnrichmentStageError = s.EnrichmentStageError
	}
	dst.WritebackFailedCount += s.WritebackFailedCount
	dst.MaxResourcesReached = dst.MaxResourcesReached || s.MaxResourcesReached
	dst.ProductNamesEmpty = dst.ProductNamesEmpty || s.ProductNamesEmpty
	dst.ResourceGroupCount = dst.ResourceGroupCount + s.ResourceGroupCount
	dst.DimensionGroupCount = dst.DimensionGroupCount + s.DimensionGroupCount
	dst.GroupCoverageMismatches = appendUniqueStrings(dst.GroupCoverageMismatches, s.GroupCoverageMismatches...)
	dst.ScopeIncomplete = dst.ScopeIncomplete || s.ScopeIncomplete
	dst.TypeResults = mergeTypeResults(dst.TypeResults, s.TypeResults)
	// scope 级 enrichment_failed_count 同样保持等于其失败类型数，见契约 §13.1。
	dst.EnrichmentFailedCount = len(dst.EnrichmentFailedTypes)
}

// mergeTypeResults 按类型键合并逐类型明细：同类型以较新的 incoming 覆盖（反映最新扫描），
// 保持首次出现顺序，输出稳定。native 模式每 region 每批次只有一份明细，合并路径罕见，
// 该实现仅为同 scope 重复摘要的防御性兜底。
func mergeTypeResults(dst, src []obsapp.CloudSyncTypeResult) []obsapp.CloudSyncTypeResult {
	if len(dst) == 0 {
		return append([]obsapp.CloudSyncTypeResult(nil), src...)
	}
	pos := make(map[string]int, len(dst))
	out := append([]obsapp.CloudSyncTypeResult(nil), dst...)
	for i, item := range out {
		pos[item.Type] = i
	}
	for _, item := range src {
		if i, ok := pos[item.Type]; ok {
			out[i] = item
			continue
		}
		pos[item.Type] = len(out)
		out = append(out, item)
	}
	return out
}

// appendUniqueStrings 把 src 中的字符串追加到 dst 并按大小写不敏感去重，保持输出稳定。
func appendUniqueStrings(dst []string, src ...string) []string {
	for _, v := range src {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if sliceContainsStringFold(dst, v) {
			continue
		}
		dst = append(dst, v)
	}
	return dst
}

// sliceContainsStringFold 按大小写不敏感判断字符串是否已存在。
func sliceContainsStringFold(values []string, target string) bool {
	for _, v := range values {
		if strings.EqualFold(strings.TrimSpace(v), target) {
			return true
		}
	}
	return false
}

func appendReason(existing, reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return existing
	}
	if strings.TrimSpace(existing) == "" {
		return reason
	}
	return existing + "; " + reason
}

func uniqueSummaryStringSlices(summaries []obsapp.CloudSyncSummary, pick func(obsapp.CloudSyncSummary) []string) []string {
	seen := map[string]struct{}{}
	out := []string{}
	for _, s := range summaries {
		for _, v := range pick(s) {
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			if _, ok := seen[v]; ok {
				continue
			}
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out
}

func marshalSyncBatchSummary(summary *SyncBatchSummaryDTO) []byte {
	if summary == nil {
		return []byte("{}")
	}
	data, err := json.Marshal(summary)
	if err != nil {
		return []byte("{}")
	}
	return data
}

func unmarshalSyncBatchSummary(data []byte) *SyncBatchSummaryDTO {
	if len(data) == 0 || string(data) == "{}" {
		return nil
	}
	var summary SyncBatchSummaryDTO
	if err := json.Unmarshal(data, &summary); err != nil {
		return nil
	}
	return &summary
}
