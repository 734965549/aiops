package application

import (
	"context"
	"time"

	"github.com/734965549/aiops/pkg/logger"
)

// ReleaseEventWorker 发版事件周期采集 worker：config-gated 默认关闭，多实例经数据库租约只允许一个实例采集。
type ReleaseEventWorker struct {
	svc  *ReleaseEventService
	done chan struct{}
}

func NewReleaseEventWorker(svc *ReleaseEventService) *ReleaseEventWorker {
	return &ReleaseEventWorker{svc: svc}
}

// Start 立即采集一轮后按 interval 周期执行；ctx 取消即退出。
func (w *ReleaseEventWorker) Start(ctx context.Context, interval time.Duration) {
	if w == nil || w.svc == nil || interval <= 0 {
		return
	}
	w.done = make(chan struct{})
	go func() {
		defer close(w.done)
		w.runOnce(ctx)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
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

func (w *ReleaseEventWorker) WaitContext(ctx context.Context) bool {
	if w == nil || w.done == nil {
		return true
	}
	select {
	case <-w.done:
		return true
	case <-ctx.Done():
		return false
	}
}

func (w *ReleaseEventWorker) runOnce(ctx context.Context) {
	summary := w.svc.CollectOnce(ctx)
	if summary.LeaseSkipped {
		logger.From(ctx).Debug("release event collect skipped: lease held by another instance")
		return
	}
}
