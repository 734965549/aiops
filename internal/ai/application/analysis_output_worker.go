package application

import (
	"context"
	"sync"
	"time"
)

// AnalysisOutputRetentionWorker 周期执行分析输出留存治理。
type AnalysisOutputRetentionWorker struct {
	service  *AnalysisOutputRetentionService
	interval time.Duration
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

func NewAnalysisOutputRetentionWorker(service *AnalysisOutputRetentionService, interval time.Duration) *AnalysisOutputRetentionWorker {
	if interval <= 0 {
		interval = time.Hour
	}
	return &AnalysisOutputRetentionWorker{service: service, interval: interval}
}

func (w *AnalysisOutputRetentionWorker) Start(parent context.Context) {
	if w == nil || w.service == nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	w.cancel = cancel
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		ticker := time.NewTicker(w.interval)
		defer ticker.Stop()
		w.service.RunOnce(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.service.RunOnce(ctx)
			}
		}
	}()
}

func (w *AnalysisOutputRetentionWorker) WaitContext(ctx context.Context) bool {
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
