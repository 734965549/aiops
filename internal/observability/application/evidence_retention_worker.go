package application

import (
	"context"
	"sync"
	"time"
)

// EvidenceRetentionWorker 周期执行证据 payload 留存治理。
// 多实例同时执行是安全的：清理按 evidence_id 幂等，重复扫描只会命中已空 payload。
type EvidenceRetentionWorker struct {
	service  *EvidenceRetentionService
	interval time.Duration
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

func NewEvidenceRetentionWorker(service *EvidenceRetentionService, interval time.Duration) *EvidenceRetentionWorker {
	if interval <= 0 {
		interval = time.Hour
	}
	return &EvidenceRetentionWorker{service: service, interval: interval}
}

func (w *EvidenceRetentionWorker) Start(parent context.Context) {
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

func (w *EvidenceRetentionWorker) WaitContext(ctx context.Context) bool {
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
