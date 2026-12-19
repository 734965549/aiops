package application

// 云资源同步的逐类型 stale 门控（从 sync_service.go 迁出——该文件持续触及架构基线，
// stale 门控是独立职责：收集/判定/例外合并均不依赖 SyncService 状态）。
// 口径权威：ops/huawei-ces-sync-contract.md §13.1；native 逐类型语义见
// docs/adr-huawei-native-first-sync.md 决策 2。

import (
	"strings"

	obsapp "github.com/734965549/aiops/internal/observability/application"
)

type discoveredScope struct {
	Region       string
	ResourceType string
}

// negativeStaleScope 表示一个需要反向 stale 标记的 region：标记该 account+region 下所有
// active 的 cloud_sync 资源（排除当前批次）为 stale，但跳过 ExceptTypes 中的类型，见 §13.1。
// 用于 CES/hybrid 权威 scope：从资源组移除的类型不在 ExceptTypes 中，会被标记 stale；
// ExceptTypes 收集不确定类型（查询失败/转换失败/持久化失败），保持 active 避免误标。
type negativeStaleScope struct {
	Region      string
	ExceptTypes []string
}

type staleScopeCollector struct {
	successfulTypes       map[string]struct{}
	queryFailedTypes      map[string]struct{}
	conversionFailedTypes map[string]struct{}
	persistFailedTypes    map[string]struct{}
	upsertedTypes         map[string]struct{}
}

func newStaleScopeCollector(successfulTypes, queryFailedTypes, conversionFailedTypes, persistFailedTypes, upsertedTypes []string) staleScopeCollector {
	return staleScopeCollector{
		successfulTypes:       lowerStringSet(successfulTypes),
		queryFailedTypes:      lowerStringSet(queryFailedTypes),
		conversionFailedTypes: lowerStringSet(conversionFailedTypes),
		persistFailedTypes:    lowerStringSet(persistFailedTypes),
		upsertedTypes:         lowerStringSet(upsertedTypes),
	}
}

func (c staleScopeCollector) scopeSnapshot() staleScopeSnapshot {
	return staleScopeSnapshot{
		SuccessfulTypes:       mapStringSetKeys(c.successfulTypes),
		QueryFailedTypes:      mapStringSetKeys(c.queryFailedTypes),
		ConversionFailedTypes: mapStringSetKeys(c.conversionFailedTypes),
		PersistFailedTypes:    mapStringSetKeys(c.persistFailedTypes),
		UpsertedTypes:         mapStringSetKeys(c.upsertedTypes),
	}
}

type staleScopeSnapshot struct {
	SuccessfulTypes       []string
	QueryFailedTypes      []string
	ConversionFailedTypes []string
	PersistFailedTypes    []string
	UpsertedTypes         []string
}

func (s staleScopeSnapshot) eligibleSuccessTypes() map[string]struct{} {
	out := map[string]struct{}{}
	for _, t := range s.SuccessfulTypes {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" {
			continue
		}
		if sliceContainsString(s.ConversionFailedTypes, t) || sliceContainsString(s.PersistFailedTypes, t) {
			continue
		}
		out[t] = struct{}{}
	}
	if len(out) > 0 {
		return out
	}
	for _, t := range s.UpsertedTypes {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" || sliceContainsString(s.PersistFailedTypes, t) {
			continue
		}
		out[t] = struct{}{}
	}
	return out
}

func (s staleScopeSnapshot) authoritativeExceptTypes() []string {
	return mergeLowerStrings(s.QueryFailedTypes, s.ConversionFailedTypes, s.PersistFailedTypes)
}

func (c *staleScopeCollector) collect(summary obsapp.CloudSyncSummary) {
	for _, t := range summary.SuccessfulTypes {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
			c.successfulTypes[t] = struct{}{}
		}
	}
	for _, t := range summary.QueryFailedTypes {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
			c.queryFailedTypes[t] = struct{}{}
		}
	}
	for _, t := range summary.ConversionFailedTypes {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
			c.conversionFailedTypes[t] = struct{}{}
		}
	}
}

func (c staleScopeCollector) structuredLogFields() map[string]any {
	snap := c.scopeSnapshot()
	return map[string]any{
		"successful_types":        snap.SuccessfulTypes,
		"query_failed_types":      snap.QueryFailedTypes,
		"conversion_failed_types": snap.ConversionFailedTypes,
		"persist_failed_types":    snap.PersistFailedTypes,
		"upserted_types":          snap.UpsertedTypes,
	}
}

// lowerStringSet 将字符串切片归一化为小写去重集合。
func lowerStringSet(values []string) map[string]struct{} {
	out := make(map[string]struct{}, len(values))
	for _, v := range values {
		if v = strings.ToLower(strings.TrimSpace(v)); v != "" {
			out[v] = struct{}{}
		}
	}
	return out
}

// nativeTypeAttention 压缩 native 逐类型明细中非 complete 类型为 type:status 列表，
// 用于批次 message 的异常可见性（权限欠配/截断/部分失败/未扫描）；全 complete 返回空。
func nativeTypeAttention(typeResults []obsapp.CloudSyncTypeResult) string {
	if len(typeResults) == 0 {
		return ""
	}
	parts := make([]string, 0, len(typeResults))
	for _, tr := range typeResults {
		if tr.Status == "" || tr.Status == obsapp.TypeStatusComplete {
			continue
		}
		parts = append(parts, tr.Type+":"+tr.Status)
	}
	return strings.Join(parts, ",")
}

// eligibleRegionTypes 计算单个 region 内允许执行逐类型 stale 的类型集合。
// 只包含本 region 查询成功（SuccessfulTypes）、且未发生转换失败/持久化失败的类型，
// 避免用跨 region 累积的 collector 快照把其他 region 的类型算进来，
// 聚合口径（全部资源组并集）必须按 region 精确判定，见 §13.1。
func eligibleRegionTypes(summary obsapp.CloudSyncSummary, persistFailedTypes map[string]struct{}) []string {
	out := make([]string, 0, len(summary.SuccessfulTypes))
	for _, t := range summary.SuccessfulTypes {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" {
			continue
		}
		if sliceContainsString(summary.ConversionFailedTypes, t) {
			continue
		}
		if _, failed := persistFailedTypes[t]; failed {
			continue
		}
		out = append(out, t)
	}
	return out
}

// isAuthoritativeScope 判断 sync_mode 是否代表权威 scope（CES 资源分组 product_names 完整定义了
// 资源组内类型集合）。权威 scope 用反向 stale 标记：不在 scope 内的类型视为已移除，见 §13.1。
// native 只覆盖固定 4 类、generic/fake 覆盖范围有限，均非权威，不能反向标记。
func isAuthoritativeScope(syncMode string) bool {
	mode := strings.ToLower(strings.TrimSpace(syncMode))
	return mode == "ces" || mode == "hybrid"
}

// mergeLowerStrings 将多组字符串合并为小写去重切片，用于聚合反向 stale 的 exceptTypes
// （QueryFailedTypes ∪ ConversionFailedTypes ∪ persistFailedTypes），见 §13.1。
func mergeLowerStrings(sets ...[]string) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0)
	for _, set := range sets {
		for _, v := range set {
			if v = strings.ToLower(strings.TrimSpace(v)); v != "" {
				if _, ok := seen[v]; ok {
					continue
				}
				seen[v] = struct{}{}
				out = append(out, v)
			}
		}
	}
	return out
}

// mapStringSetKeys 返回 map[string]struct{} 的 key 切片，用于把 persistFailedTypes 转为切片。
func mapStringSetKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
