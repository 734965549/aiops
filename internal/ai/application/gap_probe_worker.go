package application

import (
	"context"
	"sync"
	"time"

	"github.com/734965549/aiops/pkg/logger"
)

// gapProbeStartupDelay 错开启动后立即执行首轮的 pod inventory worker（60s 周期），
// 避免两者同时并发请求 CCE API 触发网关 429 限流。
const gapProbeStartupDelay = 30 * time.Second

// GapProbeWorker 周期探测 worker（证据完备性 P2-1）。
// config-gated 默认关闭；多实例部署只应在单实例启用（与既有可选 worker 口径一致）。
type GapProbeWorker struct {
	service  *GapProbeService
	interval time.Duration
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

func NewGapProbeWorker(service *GapProbeService, interval time.Duration) *GapProbeWorker {
	if interval <= 0 {
		interval = time.Hour
	}
	return &GapProbeWorker{service: service, interval: interval}
}

func (w *GapProbeWorker) Start(parent context.Context) {
	if w == nil || w.service == nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	w.cancel = cancel
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		timer := time.NewTimer(gapProbeStartupDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		ticker := time.NewTicker(w.interval)
		defer ticker.Stop()
		w.runOnce(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.runOnce(ctx)
			}
		}
	}()
}

func (w *GapProbeWorker) runOnce(ctx context.Context) {
	summary := w.service.RunOnce(ctx)
	logger.From(ctx).Info("evidence gap probe round finished",
		logger.Int("targets", summary.Targets), logger.Int("gap", summary.Gap),
		logger.Int("ok", summary.OK), logger.Int("unknown", summary.Unknown),
		logger.Int("error", summary.Error), logger.Int("upsert_errors", summary.UpsertErr))
}

func (w *GapProbeWorker) WaitContext(ctx context.Context) bool {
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
