package application

import (
	"context"
	"sync"
	"time"

	"github.com/734965549/aiops/pkg/logger"
)

// EvidenceCollectWorker 告警触发证据采集后台 worker（P1-2）。
// 周期执行到期作业；启动时自愈上一进程遗留的 stale running 作业。
// 生命周期与 alert sync worker 同 pattern：Start(parent) + WaitContext。
type EvidenceCollectWorker struct {
	collect  *EvidenceCollectService
	interval time.Duration
	batch    int
	stale    time.Duration
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

func NewEvidenceCollectWorker(collect *EvidenceCollectService, interval time.Duration, batch int, staleAfter time.Duration) *EvidenceCollectWorker {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	if batch <= 0 {
		batch = 4
	}
	if staleAfter <= 0 {
		staleAfter = 10 * time.Minute
	}
	return &EvidenceCollectWorker{collect: collect, interval: interval, batch: batch, stale: staleAfter}
}

func (w *EvidenceCollectWorker) Start(parent context.Context) {
	if w == nil || w.collect == nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	w.cancel = cancel
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		// 启动自愈：上一进程退出遗留的 running 作业转 failed，不假装仍在执行。
		if reaped := w.collect.ReapStaleRunning(ctx, time.Now().Add(-w.stale)); reaped > 0 {
			logger.From(ctx).Warn("evidence collect reaped stale running jobs", logger.Int("count", reaped))
		}
		ticker := time.NewTicker(w.interval)
		defer ticker.Stop()
		w.collect.RunOnce(ctx, w.batch)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.collect.RunOnce(ctx, w.batch)
			}
		}
	}()
}

// WaitContext 停止调度循环并等待退出；超时返回 false。
func (w *EvidenceCollectWorker) WaitContext(ctx context.Context) bool {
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
