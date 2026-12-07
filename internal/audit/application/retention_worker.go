package application

import (
	"context"
	"sync"
	"time"

	"github.com/734965549/aiops/pkg/logger"
)

// RetentionStore 保留清理所需的存储端口。
type RetentionStore interface {
	// DeleteOlderThan 删除 created_at 早于 cutoff 的行，单批最多 limit 条；
	// 返回删除条数与是否还有更多（用于分批循环）。
	DeleteOlderThan(ctx context.Context, cutoff time.Time, limit int) (int, bool, error)
}

// RetentionAuditWriter 清理审计写入口（复用操作审计自身）。
type RetentionAuditWriter interface {
	Record(ctx context.Context, in RecordInput) error
}

// RetentionWorker 审计保留清理 worker（批次 N3c）。
//
// 语义：仅在 audit.retention_days>0 时装配；每轮删除早于 cutoff 的行（分批），
// 完成后写一条 audit_retention_cleanup 审计（自身入链作为见证，含删除条数/
// cutoff/时间）。诚实登记：删除已链化行破坏链前缀连续性——见 ops/audit-contract.md §8。
type RetentionWorker struct {
	store    RetentionStore
	audit    RetentionAuditWriter
	days     int
	now      func() time.Time
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

func NewRetentionWorker(store RetentionStore, audit RetentionAuditWriter, days int) *RetentionWorker {
	return &RetentionWorker{store: store, audit: audit, days: days, now: time.Now}
}

func (w *RetentionWorker) Start(ctx context.Context, interval time.Duration) {
	if w == nil || w.store == nil || w.days <= 0 {
		return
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
				w.runOnce(ctx)
			}
		}
	}()
}

// WaitContext 停止 worker 并在 ctx 期限内等待退出；对齐平台 worker 停机惯例。
func (w *RetentionWorker) WaitContext(ctx context.Context) bool {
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

// RunOnce 执行一轮清理（导出以便测试）。
func (w *RetentionWorker) RunOnce(ctx context.Context) {
	w.runOnce(ctx)
}

func (w *RetentionWorker) runOnce(ctx context.Context) {
	cutoff := w.now().Add(-time.Duration(w.days) * 24 * time.Hour)
	total := 0
	for {
		n, more, err := w.store.DeleteOlderThan(ctx, cutoff, 500)
		if err != nil {
			logger.From(ctx).Warn("audit retention cleanup batch failed", logger.Error(err))
			return
		}
		total += n
		if !more || n == 0 {
			break
		}
	}
	if total == 0 {
		return
	}
	logger.From(ctx).Info("audit retention cleanup completed",
		logger.Int("deleted", total), logger.String("cutoff", cutoff.UTC().Format(time.RFC3339)))
	if w.audit != nil {
		// 清理行为自身入链作为见证：之后校验遇 head_truncated 可据此研判为计划内清理。
		_ = w.audit.Record(ctx, RecordInput{
			UserID: "system", ResourceType: "audit_operation", ResourceID: "retention",
			Action: "audit_retention_cleanup",
			Payload: map[string]any{
				"deleted": total,
				"cutoff":  cutoff.UTC().Format(time.RFC3339),
				"days":    w.days,
			},
		})
	}
}
