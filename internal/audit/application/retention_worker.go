package application

import (
	"context"
	"sync"
	"time"

	"github.com/734965549/aiops/internal/audit/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// RetentionStore 保留清理所需的存储端口。
type RetentionStore interface {
	// DeleteOlderThan 删除 created_at 早于 cutoff 的行，单批最多 limit 条；
	// 返回删除条数与是否还有更多（用于分批循环）。
	DeleteOlderThan(ctx context.Context, cutoff time.Time, limit int) (int, bool, error)
	// ListOlderThan 按 id 升序返回早于 cutoff 的行（归档导出用，批次 W1c）。
	ListOlderThan(ctx context.Context, cutoff time.Time, limit int) ([]domain.OperationAudit, error)
	// DeleteByAuditIDs 按业务 audit_id 删除指定行，返回删除条数（归档后精确删除）。
	DeleteByAuditIDs(ctx context.Context, auditIDs []string) (int, error)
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
	archiver *Archiver
	days     int
	now      func() time.Time
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

func NewRetentionWorker(store RetentionStore, audit RetentionAuditWriter, days int) *RetentionWorker {
	return &RetentionWorker{store: store, audit: audit, days: days, now: time.Now}
}

// SetArchiver 装配归档导出器（批次 W1c）：删除前先把待删行导出为 JSONL 归档，
// 导出失败 fail-closed 放弃整轮删除——合规证据优先于清理进度。
// 未装配保持原语义：直接删除（契约 §8.3 诚实边界继续适用）。
func (w *RetentionWorker) SetArchiver(a *Archiver) {
	w.archiver = a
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
	if w.archiver != nil {
		w.runOnceWithArchive(ctx, cutoff)
		return
	}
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
	w.writeWitness(ctx, cutoff, total, 0)
}

// runOnceWithArchive 归档模式清理（批次 W1c）：每批先导出再按 audit_id 精确删除。
// fail-closed 边界：导出失败整轮放弃删除；删除失败下轮重导出重复段，
// 重复行由归档校验端按 (chain_seq, entry_hash) 去重，不产生断链误报。
func (w *RetentionWorker) runOnceWithArchive(ctx context.Context, cutoff time.Time) {
	const batch = 500
	total, archived := 0, 0
	for {
		rows, err := w.store.ListOlderThan(ctx, cutoff, batch)
		if err != nil {
			logger.From(ctx).Warn("audit retention archive list failed", logger.Error(err))
			return
		}
		if len(rows) == 0 {
			break
		}
		if _, err := w.archiver.Export(rows, w.now()); err != nil {
			logger.From(ctx).Error("audit retention archive export failed, cleanup aborted (fail-closed)", logger.Error(err))
			return
		}
		ids := make([]string, 0, len(rows))
		for i := range rows {
			ids = append(ids, rows[i].ID)
		}
		n, err := w.store.DeleteByAuditIDs(ctx, ids)
		if err != nil {
			logger.From(ctx).Warn("audit retention delete after archive failed", logger.Error(err))
			return
		}
		total += n
		archived += len(rows)
		if len(rows) < batch {
			break
		}
	}
	if total == 0 {
		return
	}
	w.writeWitness(ctx, cutoff, total, archived)
}

func (w *RetentionWorker) writeWitness(ctx context.Context, cutoff time.Time, total, archived int) {
	logger.From(ctx).Info("audit retention cleanup completed",
		logger.Int("deleted", total), logger.Int("archived", archived),
		logger.String("cutoff", cutoff.UTC().Format(time.RFC3339)))
	if w.audit != nil {
		// 清理行为自身入链作为见证：之后校验遇 head_truncated 可据此研判为计划内清理。
		payload := map[string]any{
			"deleted": total,
			"cutoff":  cutoff.UTC().Format(time.RFC3339),
			"days":    w.days,
		}
		if w.archiver != nil {
			payload["archived"] = archived
			payload["archive_dir"] = w.archiver.Dir()
		}
		_ = w.audit.Record(ctx, RecordInput{
			UserID: "system", ResourceType: "audit_operation", ResourceID: "retention",
			Action:  "audit_retention_cleanup",
			Payload: payload,
		})
	}
}
