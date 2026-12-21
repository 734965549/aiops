package application

import (
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
)

type MetricQueryResult struct {
	Series     []domain.MetricSeries `json:"series"`
	EvidenceID string                `json:"evidence_id"`
	Query      domain.MetricQuery    `json:"-"`
	TraceID    string                `json:"-"`
}

type LogSearchResult struct {
	Entries    []domain.LogEntry `json:"entries"`
	EvidenceID string            `json:"evidence_id"`
}

type TraceQueryResult struct {
	Spans      []domain.TraceSpan `json:"spans"`
	EvidenceID string             `json:"evidence_id"`
}

type TopologyQueryResult struct {
	Topology   domain.TopologySnapshot `json:"topology"`
	EvidenceID string                  `json:"evidence_id"`
}

type AssetDiscoveryResult struct {
	Resources  []domain.CloudResource `json:"resources"`
	EvidenceID string                 `json:"evidence_id"`
	// HasMore 表示因达到查询上限而截断（云端仍有更多资源）。Asset Sync 通用同步路径据此
	// 跳过该类型 stale 标记，避免未返回资源被误标 stale，见 ops/huawei-ces-sync-contract.md §13.1。
	HasMore bool `json:"has_more,omitempty"`
}

type AlertRuleQueryResult struct {
	Rules      []domain.AlertRule `json:"rules"`
	EvidenceID string             `json:"evidence_id"`
}

// AssetFullSyncQuery 全量同步查询（专供 Asset Sync，不受交互查询 limit<=500 限制），
// 见 ops/huawei-ces-sync-contract.md §7.2。
type AssetFullSyncQuery struct {
	AccountID    string
	Provider     string
	Region       string
	MaxResources int
	// Account 是 TriggerSync 时冻结的账号配置快照。非 nil 时 QueryService 跳过 DB 重读，
	// 直接用它构造 ProviderContext，保证整个同步批次使用同一套 sync_mode/resource_group/project_id 配置，
	// 避免同步窗口内修改账号配置导致同批次混用多套配置，见 §13.2。
	// json:\"-\" 防止被 hashQuery 序列化进 evidence。
	Account *domain.AccountSnapshot `json:"-"`
}

// ResourceGroupSelectionAllGroups 是聚合口径的资源组选择方式标识：
// 未指定资源组且默认候选名均未命中时，按该 project/region 下全部资源组的并集发现资源。
// 该口径下资源组并集不等于账号全部资源（未归入任何分组的资源不在其中），
// 因此禁止区域级反向 stale，只按成功查询的类型逐类型标记，见 §8.4/§13.1。
const ResourceGroupSelectionAllGroups = "all_groups"

// ShowResourceGroup 响应 resource_level 的取值，见 dimension 组支持方案 §4.5。
// 仅 ResourceLevelProduct 且 product_names 非空时，scope 才是权威范围，允许区域级反向 stale；
// ResourceLevelDimension 的组按服务枚举 + 资源实际维度发现，不是权威 scope，
// 只按成功查询的类型逐类型 stale，禁止区域级反向标记。
const (
	ResourceLevelProduct   = "product"
	ResourceLevelDimension = "dimension"
)

// native 逐类型枚举状态，见 docs/adr-huawei-native-first-sync.md 决策 2 与契约 §13.1。
const (
	// TypeStatusComplete 分页完整拉到底、无子服务失败、未触及预算——权威，允许逐类型 stale。
	TypeStatusComplete = "complete"
	// TypeStatusTruncated 触及逐类型预算或全局保险丝被裁剪——资源有效可入库，禁止该类型 stale。
	TypeStatusTruncated = "truncated"
	// TypeStatusPartial 部分子服务/子查询失败（如 dms.kafka）——资源有效可入库，禁止该类型 stale。
	TypeStatusPartial = "partial"
	// TypeStatusQueryFailed List API 失败——无任何枚举数据，禁止该类型 stale。
	TypeStatusQueryFailed = "query_failed"
	// TypeStatusNotScanned 全局保险丝耗尽后未扫描——该类型本轮状态未知，禁止 stale。
	TypeStatusNotScanned = "not_scanned"
)

// CloudSyncTypeResult native 模式逐类型枚举明细，见 docs/adr-huawei-native-first-sync.md 决策 2。
// 每类型独立记录枚举状态与裁剪后发现数，批次摘要/排障/UI 直接消费。
type CloudSyncTypeResult struct {
	Type       string `json:"type"`
	Status     string `json:"status"`
	Discovered int    `json:"discovered"`
}

// CloudSyncSummary 云资源全量同步摘要，用于回写 batch message，见 ops/huawei-ces-sync-contract.md §7.2。
// 字段分层以契约 §3.3 为准：对账字段用于验收与归档，门控字段驱动 stale/partial/finalize，
// 诊断字段用于排障，展示字段仅用于 UI 说明。
// EnrichedCount / EnrichmentFailedTypes 仅 hybrid 模式下填充，见 §8.2。
type CloudSyncSummary struct {
	Region    string `json:"region"`
	ProjectID string `json:"project_id,omitempty"`
	// ProjectIDSource 标识本 scope project_id 的解析来源：explicit=region_projects 命中，
	// fallback=回落账号顶层 project_id。多区域账号缺失映射时 fallback 通常意味着跨 project
	// 查不到资源，必须在摘要显式可见（多区域收口 P1-5）。
	ProjectIDSource string `json:"project_id_source,omitempty"`
	// SyncMode 标识本 scope 的同步路径；native 仅作为兼容/回退路径，不应被当成与 CES 等价的主路径。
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
	Discovered             int      `json:"discovered"`
	FailedScopes           []string `json:"failed_scopes,omitempty"`
	SuccessfulTypes        []string `json:"successful_types,omitempty"`
	// QueryFailedTypes 记录存在 scope 查询失败的类型；该类型已从 SuccessfulTypes 剔除，见 §13.1。
	QueryFailedTypes      []string `json:"query_failed_types,omitempty"`
	UnknownNamespaceCount int      `json:"unknown_namespace_count,omitempty"`
	InvalidResourceCount  int      `json:"invalid_resource_count,omitempty"`
	// ConversionFailedTypes 记录存在资源转换失败的类型，sync_service 据此禁止该类型执行 stale，见 §13。
	ConversionFailedTypes []string `json:"conversion_failed_types,omitempty"`
	ProductNamesEmpty     bool     `json:"product_names_empty,omitempty"`
	// ResourceLevel 记录 ShowResourceGroup 响应的 resource_level（product|dimension）。
	// 仅 product 级且 product_names 非空时 scope 权威，允许反向 stale。见 §8.5/§13.1。
	ResourceLevel string `json:"resource_level,omitempty"`
	// ResourceGroupCount 记录本轮实际覆盖的资源组数量。
	// 聚合口径（全部资源组并集）下 > 1，单组口径下为 1。见 §8.4。
	ResourceGroupCount int `json:"resource_group_count,omitempty"`
	// DimensionGroupCount 记录本轮覆盖的 dimension 级资源组数量（顶层 summary 为各 scope 求和）。
	// dimension 组按已知 namespace 服务枚举 + 资源实际维度发现，不是权威 scope，
	// 见 dimension 组支持方案 §4.2/§4.5/§4.7。
	DimensionGroupCount int `json:"dimension_group_count,omitempty"`
	// GroupCoverageMismatches 记录组级覆盖对账不符的 dimension 组名：组声明 total 大于实际
	// 拉取数且差值无法被既有计数解释（组内未知 namespace 服务未被枚举查询）。命中时
	// ScopeIncomplete 必须为 true，该 region 禁止任何 stale，见 dimension 组支持方案 §4.6。
	GroupCoverageMismatches []string `json:"group_coverage_mismatches,omitempty"`
	// ScopeIncomplete 表示聚合口径下有资源组未能覆盖（ShowResourceGroup 失败、
	// resource_level 未知、dimension 组覆盖对账不符等），scope 不完整，调用方必须禁止该 scope 的反向 stale。见 §8.4/§13.1。
	ScopeIncomplete bool `json:"scope_incomplete,omitempty"`
	// CESOverlayMatched native 模式 CES 观测增强（N4a）合并进 native 行的资源数；
	// 仅 extra_config ces_overlay=true 且覆盖发现成功时有值。
	CESOverlayMatched int `json:"ces_overlay_matched,omitempty"`
	// CESOverlayError 记录覆盖发现失败原因（如权限缺失/接口错误）；覆盖失败不污染
	// native 发现权威，仅如实登记，见 ops/huawei-ces-sync-contract.md。
	CESOverlayError string `json:"ces_overlay_error,omitempty"`
	// CESOverlayTruncated 覆盖轮触及行预算：合并覆盖不完整，未命中行不携带 CES 观测键。
	CESOverlayTruncated bool `json:"ces_overlay_truncated,omitempty"`
	// MaxResourcesReached 表示因达到上限而提前终止，调用方必须禁止该 scope 执行 stale，见 §13。
	// native 模式下语义细化为逐类型事件：任一类型触及逐类型预算、或全局保险丝耗尽时为 true——
	// 被截断/未扫描类型本就不在 SuccessfulTypes 中（逐类型天然保守），其余 complete 类型
	// 的逐类型 stale 不受影响，与 CES 混合行截断的"整 region 禁 stale"语义区分，见 ADR 决策 2。
	MaxResourcesReached bool `json:"max_resources_reached,omitempty"`
	// TypeResults native 模式逐类型枚举明细（29 类全量登记，含 not_scanned），仅 native 填充。
	// 存在性是 native 逐类型门控的判别依据：asset 层据此按单 region 精确判定可 stale 类型，
	// 不再套用 CES 混合行截断的整 region 禁 stale 保守，见 ADR 决策 2 与契约 §13.1。
	TypeResults []CloudSyncTypeResult `json:"type_results,omitempty"`
	// PartialReason 固化本轮 partial 的显式原因，便于运维无需展开细节也能快速识别风险来源。
	PartialReason         string   `json:"partial_reason,omitempty"`
	ConfigModeFallback    bool     `json:"config_mode_fallback,omitempty"`
	EnrichedCount         int      `json:"enriched_count,omitempty"`
	EnrichmentFailedCount int      `json:"enrichment_failed_count,omitempty"`
	EnrichmentFailedTypes []string `json:"enrichment_failed_types,omitempty"`
	// EnrichmentWarnings 记录 best-effort 增强缺失（如 dms.kafka、dms.rocketmq、vpc.subnet_count），
	// 不影响批次状态，独立于 EnrichmentFailedTypes。见 §8.2。
	EnrichmentWarnings []string `json:"enrichment_warnings,omitempty"`
	// EnrichmentStageError 记录增强阶段整体致命错误（如端口不可用），与 per-type 失败区分。
	// 该字段非空时驱动 partial 判定，但不递增 EnrichmentFailedCount。
	EnrichmentStageError string `json:"enrichment_stage_error,omitempty"`
	// EnrichmentStatus 统一压缩增强结果：success / warning / partial / failed，供前端和排障直接消费。
	EnrichmentStatus string `json:"enrichment_status,omitempty"`
	// WritebackFailedCount 记录 label 回写阶段失败次数，与 enrichment 失败区分。
	WritebackFailedCount int `json:"writeback_failed_count,omitempty"`
}

// AssetFullSyncResult 全量同步结果。
type AssetFullSyncResult struct {
	Resources  []domain.CloudResource `json:"resources"`
	Summary    CloudSyncSummary       `json:"summary"`
	EvidenceID string                 `json:"evidence_id"`
}

// AssetFullSyncEnrichmentResult 表示第二阶段增强输出，资源会在原切片上原地合并 labels。
// Enriched 是实际合并了 label 的资源子集（拷贝），供调用方带租约回写 labels；
// 未被原生 API 命中的资源不在其中，避免无意义回写。
type AssetFullSyncEnrichmentResult struct {
	Summary  CloudSyncSummary       `json:"summary"`
	Enriched []domain.CloudResource `json:"enriched,omitempty"`
}

func deriveEnrichmentStatus(summary *CloudSyncSummary) string {
	if summary == nil {
		return ""
	}
	if strings.TrimSpace(summary.EnrichmentStageError) != "" {
		if strings.Contains(strings.ToLower(summary.EnrichmentStageError), "lease lost") {
			return "failed"
		}
		return "failed"
	}
	if summary.WritebackFailedCount > 0 {
		return "failed"
	}
	if summary.MaxResourcesReached || summary.ProductNamesEmpty {
		return "partial"
	}
	if summary.EnrichmentFailedCount > 0 {
		if summary.EnrichmentFailedCount == len(summary.EnrichmentFailedTypes) {
			return "partial"
		}
		return "failed"
	}
	if len(summary.EnrichmentWarnings) > 0 {
		return "warning"
	}
	return "success"
}
