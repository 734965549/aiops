package application

import (
	"github.com/734965549/aiops/internal/asset/domain"
)

// 周期编织批次窗口轮转（第二层自动织网常态化）。
//
// 问题：计划批次数（资源数 / batch_size）超过 max_batches_per_run 成本上限时，
// 若每轮都取确定性切批序的前缀，被裁剪的尾部批次永远得不到编织机会——周期
// 触发反复执行同一前缀，既不新增覆盖又持续消耗 token。
//
// 方案：周期触发且发生截断时，本轮从上一已结束周期批次的 (offset + 已执行批次数)
// 对当前计划批次数取模处环形选取窗口；上轮完整覆盖（未截断）或无历史时从头开始。
// 成本纪律（单轮 max_batches 上限）不变，多个周期轮转覆盖全部计划批次。手动触发
// 保持从前缀开始（显式操作预期稳定可重放），不推进/不消费周期轮转状态。

// resolvePeriodicBatchOffset 计算本轮周期编织的起始批次偏移。
// 仅当上一周期批次真实发生截断且执行了至少一个批次时推进；否则从 0 开始。
func resolvePeriodicBatchOffset(previous *domain.TopologyWeaveRun, plannedBatches int) int {
	if previous == nil || plannedBatches <= 0 || previous.BatchesCapped <= 0 {
		return 0
	}
	executed := previous.BatchesCompleted + previous.BatchesFailed
	if executed <= 0 {
		return 0
	}
	offset := (previous.BatchOffset + executed) % plannedBatches
	if offset < 0 {
		offset += plannedBatches
	}
	return offset
}

// selectWeaveBatchWindow 按起始偏移环形选取最多 maxBatches 个批次。
// 计划批次数不超过上限时原样返回全量批次（完整覆盖，顺序不变）。
func selectWeaveBatchWindow(batches []weaveBatch, offset, maxBatches int) []weaveBatch {
	if len(batches) == 0 || maxBatches <= 0 {
		return nil
	}
	if len(batches) <= maxBatches {
		return batches
	}
	offset %= len(batches)
	if offset < 0 {
		offset += len(batches)
	}
	out := make([]weaveBatch, 0, maxBatches)
	for i := 0; i < maxBatches; i++ {
		out = append(out, batches[(offset+i)%len(batches)])
	}
	return out
}
