package application

import (
	"context"
	"sync"
	"time"

	"github.com/734965549/aiops/pkg/logger"
)

// 编织边生命周期 worker（W5）：周期驱动重验/升降档/冲突让步/负样本统计。
// 模式与 CandidateExpiryWorker 一致——单实例部署假设下的周期维护任务；
// 每轮全量扫描成本远低于编织推理（验证器纯函数无模型调用），默认间隔 1 小时。

// TopologyWeaveLifecycleWorker 生命周期周期触发器。
type TopologyWeaveLifecycleWorker struct {
	service *TopologyWeaveLifecycleService
	enabled func(context.Context) bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func NewTopologyWeaveLifecycleWorker(service *TopologyWeaveLifecycleService) *TopologyWeaveLifecycleWorker {
	return &TopologyWeaveLifecycleWorker{service: service}
}

// SetEnabledGate 注入运行时开关检查（装配层绑定运行时设置服务）；每轮 tick 前检查。
func (w *TopologyWeaveLifecycleWorker) SetEnabledGate(gate func(context.Context) bool) {
	if w != nil {
		w.enabled = gate
	}
}

// Start 启动周期循环；首轮在首个 tick 后执行（与候选过期 worker 同——启动期让位于同步 warmup）。
func (w *TopologyWeaveLifecycleWorker) Start(ctx context.Context, interval time.Duration) {
	if w == nil || w.service == nil {
		return
	}
	if interval <= 0 {
		interval = time.Hour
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
				w.runOnce(ctx)
			}
		}
	}()
}

// WaitContext 停止 worker 并在 ctx 期限内等待退出；对齐平台 worker 停机惯例。
func (w *TopologyWeaveLifecycleWorker) WaitContext(ctx context.Context) bool {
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

func (w *TopologyWeaveLifecycleWorker) runOnce(ctx context.Context) {
	summary, err := w.service.RunOnce(ctx)
	if err != nil {
		logger.From(ctx).Warn("topology weave lifecycle round failed", logger.Error(err))
		return
	}
	transitions := summary.Upgraded + summary.Downgraded + summary.ConflictYielded
	if transitions > 0 {
		logger.From(ctx).Info("topology weave lifecycle round completed",
			logger.Int("scanned", summary.Scanned),
			logger.Int("upgraded", summary.Upgraded),
			logger.Int("downgraded", summary.Downgraded),
			logger.Int("conflict_yielded", summary.ConflictYielded))
	}
}
