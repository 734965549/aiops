package huawei

import "github.com/734965549/aiops/internal/observability/domain"

// NativeTypeResult 单资源类型的原生 List API 逐类型发现结果（native-first N1，
// 见 docs/adr-huawei-native-first-sync.md 决策 2）。
//
// 分页截断探测在客户端内部完成：客户端按 budget+1 拉取，超出 budget 即判定截断并
// 裁剪到 budget，调用方不再需要外置 +1 探测。逐类型语义：
//
//   - Resources 有效可入库，无论 Truncated/Partial 如何；
//   - Truncated/Partial 只影响该类型的 stale 权威判定，不影响资源入库。
type NativeTypeResult struct {
	// Resources 已按 budget 裁剪后的资源列表。
	Resources []domain.CloudResource
	// Warnings best-effort 子服务/可选字段失败 scope（如 dms.kafka、dms.rocketmq），
	// 语义与 ops/huawei-ces-sync-contract.md §8.2 一致。
	Warnings []string
	// Truncated 表示触及 budget 截断：云端可能仍有更多资源未返回。
	// 该类型不得计入 SuccessfulTypes，禁止 stale，见 §13.1。
	Truncated bool
	// Partial 表示类型的部分子服务/子查询失败（如 dms.kafka 失败但 rocketmq 成功）。
	// 已返回资源有效可入库，但枚举不完整，该类型同样不得计入 SuccessfulTypes。
	Partial bool
}

// Complete 表示该类型本轮枚举权威完整：分页拉到底、无子服务失败、未触及预算截断。
// 只有 Complete 的类型才允许参与逐类型 stale，见 ADR 决策 2 与 §13.1。
func (r NativeTypeResult) Complete() bool {
	return !r.Truncated && !r.Partial
}

// trimNativeTypeResult 按 budget 裁剪并判定截断：拉取量超出 budget 表示云端仍有更多资源
// （客户端内部已按 budget+1 探测）。被截断类型只保留前 budget 条，资源仍有效可入库。
func trimNativeTypeResult(out []domain.CloudResource, budget int) NativeTypeResult {
	if len(out) > budget {
		return NativeTypeResult{Resources: out[:budget], Truncated: true}
	}
	return NativeTypeResult{Resources: out}
}
