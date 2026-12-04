package application

import (
	"context"
	"time"

	"github.com/734965549/aiops/pkg/logger"
)

// syncReapInterval 周期 reaper 默认扫描间隔：租约 TTL 5 分钟崩溃批次最坏在该量级内被回收。
const syncReapInterval = time.Minute

// StartReaper 启动周期后台 reaper：扫描全部账号租约过期的 running 批次并标记 failed，
// 保证无人再次触发同步的账号也能自愈（此前仅依赖下一次同账号 TriggerSync 内联 reap）。
// 多实例并发安全：ReapAllExpiredRunning 为单条原子 UPDATE ... RETURNING，
// 行锁串行化 + WHERE 重评估保证同批次不会被重复回收、重复写审计。
// 随 shutdownCtx 取消退出，复用 SyncService.wg 纳入关闭等待。
func (s *SyncService) StartReaper(interval time.Duration) {
	if s == nil || s.batches == nil {
		return
	}
	if interval <= 0 {
		interval = syncReapInterval
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		s.reapExpiredBatches(s.shutdownCtx)
		for {
			select {
			case <-s.shutdownCtx.Done():
				return
			case <-ticker.C:
				s.reapExpiredBatches(s.shutdownCtx)
			}
		}
	}()
}

func (s *SyncService) reapExpiredBatches(ctx context.Context) {
	reaped, err := s.batches.ReapAllExpiredRunning(ctx, time.Now().UTC())
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		logger.From(ctx).Warn("reap expired sync batches failed", logger.Error(err))
		return
	}
	if len(reaped) == 0 {
		return
	}
	logger.From(ctx).Info("reaped expired running sync batches", logger.Int("count", len(reaped)))
	// 审计用脱离取消的短 context：批次行已落 failed 不会被再次 reap，
	// 若随 shutdown 取消丢失审计即永久缺失；actor 取各批次 triggered_by。
	auditCtx := logger.WithContext(context.WithoutCancel(ctx), logger.From(ctx))
	auditCtx, cancel := context.WithTimeout(auditCtx, syncTerminalCtxTimeout)
	defer cancel()
	s.recordSyncReaped(auditCtx, reaped)
}
