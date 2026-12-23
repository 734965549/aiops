package application

import (
	"context"
	"sync"
	"time"
)

// 编织周期 worker（adr-huawei-native-first-sync W3，Q5 决策）。
//
// 默认关闭、手动触发先行——config 门控在装配层（main.go）判定；
// 启用后以固定间隔触发 RunPeriodic。周期语义是"有机会就织一轮"：
// 已有批次在跑时静默跳过（服务内并发守卫），无模型可用时静默跳过。
// 多实例部署只应单实例启用（与平台其他维护 worker 同一登记口径）。

// TopologyWeaveWorker 周期编织触发器。
type TopologyWeaveWorker struct {
	service *TopologyWeaveService
	enabled func(context.Context) bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func NewTopologyWeaveWorker(service *TopologyWeaveService) *TopologyWeaveWorker {
	return &TopologyWeaveWorker{service: service}
}

// SetEnabledGate 注入运行时开关检查（装配层绑定运行时设置服务）；
// nil 视为始终允许（直接构造 worker 的单测）。每轮 tick 前检查，关闭即跳过本轮。
func (w *TopologyWeaveWorker) SetEnabledGate(gate func(context.Context) bool) {
	if w != nil {
		w.enabled = gate
	}
}

// Start 以 interval 周期触发；interval<=0 用默认 6h（ADR Q5 建议周期，与资产同步错峰）。
func (w *TopologyWeaveWorker) Start(ctx context.Context, interval time.Duration) {
	if w == nil || w.service == nil {
		return
	}
	if interval <= 0 {
		interval = 6 * time.Hour
	}
	ctx, cancel := context.WithCancel(ctx)
	w.cancel = cancel
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if w.enabled != nil && !w.enabled(ctx) {
					continue
				}
				w.service.RunPeriodic(ctx)
			}
		}
	}()
}

// WaitContext 停止 worker 并在 ctx 期限内等待退出；对齐平台 worker 停机惯例。
// 注意：停止的是"触发器"——已在执行的编织批次经 context.WithoutCancel 脱离
// 触发上下文生命周期，不随 worker 停止而取消；进程退出时批次被硬中断，
// 遗留 running 批次行不自动回收（v1 如实登记的限制，见 ops/ai-contract.md §10.32）。
func (w *TopologyWeaveWorker) WaitContext(ctx context.Context) bool {
	if w == nil {
		return true
	}
	if w.cancel != nil {
		w.cancel()
	}
	done := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}
