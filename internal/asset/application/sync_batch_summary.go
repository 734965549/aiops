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

// 这里保留全量 summary，避免 message 再承担半结构化协议职责。
//
// 计数口径见 ops/cloud-observability-contract.md §5.5 与
// ops/huawei-ces-sync-contract.md §9.5：
//
//	raw_fetched_count        = mapped_count + invalid_resource_count
//	mapped_count             = unique_discovered_count + duplicate_count
//	unique_discovered_count  = persisted_count + persist_failed_count
type SyncBatchSummaryDTO struct {
	SyncMode              string   `json:"sync_mode,omitempty"`
	ResourceGroupName     string   `json:"resource_group_name,omitempty"`
	ResourceGroupID       string   `json:"resource_group_id,omitempty"`
	Projects              []string `json:"projects,omitempty"`
	Regions               []string `json:"regions,omitempty"`
	CESTotal              int      `json:"ces_total,omitempty"`
	RawFetchedCount       int      `json:"raw_fetched_count,omitempty"`
	MappedCount           int      `json:"mapped_count,omitempty"`
	UniqueDiscoveredCount int      `json:"unique_discovered_count,omitempty"`
	PersistedCount        int      `json:"persisted_count,omitempty"`
	// CompletedCount 是完成数，在 summary 汇总口径下等于 PersistedCount，见契约 §5.5。
	CompletedCount     int      `json:"completed_count,omitempty"`
	DuplicateCount     int      `json:"duplicate_count,omitempty"`
	PersistFailedCount int      `json:"persist_failed_count,omitempty"`
	DiscoveredCount    int      `json:"discovered_count,omitempty"`
	FailedScopes       []string `json:"failed_scopes,omitempty"`
	EnrichedCount      int      `json:"enriched_count,omitempty"`
	// EnrichmentFailedCount 必须等于 len(EnrichmentFailedTypes)，见契约 §13.1 不变式。
	EnrichmentFailedCount int      `json:"enrichment_failed_count,omitempty"`
	EnrichmentFailedTypes []string `json:"enrichment_failed_types,omitempty"`
	EnrichmentWarnings    []string `json:"enrichment_warnings,omitempty"`
	EnrichmentStageError  string   `json:"enrichment_stage_error,omitempty"`
	WritebackFailedCount  int      `json:"writeback_failed_count,omitempty"`
	UnknownNamespaceCount int      `json:"unknown_namespace_count,omitempty"`
	InvalidResourceCount  int      `json:"invalid_resource_count,omitempty"`
	MaxResourcesReached   bool     `json:"max_resources_reached,omitempty"`
	ProductNamesEmpty     bool     `json:"product_names_empty,omitempty"`
	PartialReason         string   `json:"partial_reason,omitempty"`
	QueryFailedTypes      []string `json:"query_failed_types,omitempty"`
	ConversionFailedTypes []string `json:"conversion_failed_types,omitempty"`
	// ResourceGroupCount 记录本 scope 实际覆盖的资源组数量；聚合口径（全部资源组并集）下 > 1。
	ResourceGroupCount int `json:"resource_group_count,omitempty"`
	// DimensionGroupCount 记录本 scope 覆盖的 dimension 级资源组数量；顶层为各 scope 求和。
	// dimension 组按服务枚举 + 资源实际维度发现，不是权威 scope，见 dimension 组支持方案 §4.5/§4.7。
	DimensionGroupCount int `json:"dimension_group_count,omitempty"`
	// GroupCoverageMismatches 记录组级覆盖对账不符的 dimension 组名（声明 total 大于实际拉取数
	// 且差值不可解释），命中即 scope_incomplete，该 region 禁止任何 stale，见方案 §4.6。
	GroupCoverageMismatches []string `json:"group_coverage_mismatches,omitempty"`
	// ScopeIncomplete 表示聚合口径下有资源组未被覆盖，该 scope 禁止 stale 标记。
	ScopeIncomplete bool `json:"scope_incomplete,omitempty"`
	// CESOverlayMatched native 模式 CES 观测增强（N4a）合并行数汇总，见 ops/huawei-ces-sync-contract.md。
	CESOverlayMatched int `json:"ces_overlay_matched,omitempty"`
	// CESOverlayError 覆盖发现失败原因（首个非空）；覆盖失败不影响 native 发现权威。
	CESOverlayError string `json:"ces_overlay_error,omitempty"`
	// CESOverlayTruncated 任一 scope 覆盖轮触及行预算：合并覆盖不完整。
	CESOverlayTruncated bool `json:"ces_overlay_truncated,omitempty"`
	// Scopes 是逐 region/project/resource_group 的明细。多区域排查必须读取本字段，
	// 顶层聚合字段会丢失归属关系，见 ops/huawei-ces-sync-contract.md §15.3。
	Scopes []SyncBatchScopeSummaryDTO `json:"scopes,omitempty"`
}

// SyncBatchScopeSummaryDTO 是 summary.scopes[] 的逐 scope 明细，
// 结构见 ops/cloud-observability-contract.md §5.5 与 ops/huawei-ces-sync-contract.md §15.3。
// 失败 region 同样写入本明细，并补齐 project_id/sync_mode/resource_group_*，
// 便于定位"哪个 region 失败、用了哪个 project/group"。
type SyncBatchScopeSummaryDTO struct {
	Region                 string   `json:"region"`
	ProjectID              string   `json:"project_id,omitempty"`
	// ProjectIDSource 标识 project_id 解析来源（explicit=region_projects 命中 / fallback=顶层回落），
	// 多区域缺失映射显式可见，见 ops/huawei-ces-sync-contract.md。
	ProjectIDSource        string   `json:"project_id_source,omitempty"`
	SyncMode               string   `json:"sync_mode,omitempty"`
	ResourceGroupID        string   `json:"resource_group_id,omitempty"`
	ResourceGroupName      string   `json:"resource_group_name,omitempty"`
	ResourceGroupSelection string   `json:"resource_group_selection,omitempty"`
	CESTotal               int      `json:"ces_total,omitempty"`
	RawFetchedCount        int      `json:"raw_fetched_count,omitempty"`
	MappedCount            int      `json:"mapped_count,omitempty"`
	UniqueDiscoveredCount  int      `json:"unique_discovered_count,omitempty"`
	PersistedCount         int      `json:"persisted_count,omitempty"`
	DuplicateCount         int      `json:"duplicate_count,omitempty"`
	PersistFailedCount     int      `json:"persist_failed_count,omitempty"`
	DiscoveredCount        int      `json:"discovered_count,omitempty"`
	FailedScopes           []string `json:"failed_scopes,omitempty"`
	SuccessfulTypes        []string `json:"successful_types,omitempty"`
	QueryFailedTypes       []string `json:"query_failed_types,omitempty"`
	ConversionFailedTypes  []string `json:"conversion_failed_types,omitempty"`
	UnknownNamespaceCount  int      `json:"unknown_namespace_count,omitempty"`
	InvalidResourceCount   int      `json:"invalid_resource_count,omitempty"`
	EnrichedCount          int      `json:"enriched_count,omitempty"`
	EnrichmentFailedCount  int      `json:"enrichment_failed_count,omitempty"`
	EnrichmentFailedTypes  []string `json:"enrichment_failed_types,omitempty"`
	EnrichmentWarnings     []string `json:"enrichment_warnings,omitempty"`
	EnrichmentStageError   string   `json:"enrichment_stage_error,omitempty"`
	WritebackFailedCount   int      `json:"writeback_failed_count,omitempty"`
	MaxResourcesReached    bool     `json:"max_resources_reached,omitempty"`
	ProductNamesEmpty      bool     `json:"product_names_empty,omitempty"`
	// ResourceGroupCount 记录本 scope 实际覆盖的资源组数量；聚合口径（全部资源组并集）下 > 1。
	ResourceGroupCount int `json:"resource_group_count,omitempty"`
	// DimensionGroupCount 记录本 scope 覆盖的 dimension 级资源组数量；顶层为各 scope 求和。
	DimensionGroupCount int `json:"dimension_group_count,omitempty"`
	// GroupCoverageMismatches 记录组级覆盖对账不符的 dimension 组名，见 dimension 组支持方案 §4.6。
	GroupCoverageMismatches []string `json:"group_coverage_mismatches,omitempty"`
	// ScopeIncomplete 表示聚合口径下有资源组未被覆盖，该 scope 禁止 stale 标记。
	ScopeIncomplete bool `json:"scope_incomplete,omitempty"`
	// CESOverlayMatched native 模式 CES 观测增强（N4a）本 scope 合并行数。
	CESOverlayMatched int `json:"ces_overlay_matched,omitempty"`
	// CESOverlayError 覆盖发现失败原因；覆盖失败不影响 native 发现权威。
	CESOverlayError string `json:"ces_overlay_error,omitempty"`
	// CESOverlayTruncated 覆盖轮触及行预算：合并覆盖不完整。
	CESOverlayTruncated bool `json:"ces_overlay_truncated,omitempty"`
	// TypeResults native 模式逐类型枚举明细（16 类全量登记，含 not_scanned），仅 native 填充；
	// 非 complete 类型同时压缩进批次 message 的 type_attention 键，见 ops/huawei-ces-sync-contract.md §8.3。
	TypeResults []obsapp.CloudSyncTypeResult `json:"type_results,omitempty"`
}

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
		CESOverlayMatched:       sumSummaryInt(summaries, func(s obsapp.CloudSyncSummary) int { return s.CESOverlayMatched }),
		CESOverlayError:         firstSummaryString(summaries, func(s obsapp.CloudSyncSummary) string { return s.CESOverlayError }),
		CESOverlayTruncated:     anySummaryBool(summaries, func(s obsapp.CloudSyncSummary) bool { return s.CESOverlayTruncated }),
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
		ProjectIDSource:         s.ProjectIDSource,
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
		CESOverlayMatched:       s.CESOverlayMatched,
		CESOverlayError:         s.CESOverlayError,
		CESOverlayTruncated:     s.CESOverlayTruncated,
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
	dst.CESOverlayMatched += s.CESOverlayMatched
	if dst.CESOverlayError == "" {
		dst.CESOverlayError = s.CESOverlayError
	}
	dst.CESOverlayTruncated = dst.CESOverlayTruncated || s.CESOverlayTruncated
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
