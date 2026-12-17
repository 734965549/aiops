package application

import (
	"context"
	"sync"
	"time"

	"github.com/734965549/aiops/internal/alert/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// silenceExpiryBatch 单轮处理批量上限，避免长静默积压时一轮占住 worker。
const silenceExpiryBatch = 100

// ExpireSilences 恢复全部到期静默（W4c）：silenced → new，语义与手动
// Unsilence 一致（事件 + 审计），actor 为 system。返回恢复条数。
// 单条失败不阻断其余——best-effort worker 语义，错误记日志。
func (s *AlertService) ExpireSilences(ctx context.Context, now time.Time) (int, error) {
	if s == nil || s.alerts == nil {
		return 0, nil
	}
	expired, err := s.alerts.ListExpiredSilenced(ctx, now, silenceExpiryBatch)
	if err != nil {
		return 0, err
	}
	restored := 0
	for i := range expired {
		alert := &expired[i]
		if !domain.CanUnsilence(alert.Status) {
			continue // 静默期内外部 resolved 等已改变状态——不动
		}
		alert.Status = domain.StatusNew
		alert.SilencedUntil = nil
		if err := s.alerts.Update(ctx, alert); err != nil {
			logger.From(ctx).Warn("silence expiry update failed",
				logger.String("alert_id", alert.ID), logger.Error(err))
			continue
		}
		// 事件/审计失败不阻断状态恢复——best-effort 与手动链路一致。
		_ = s.recordEvent(ctx, alert.ID, domain.EventUnsilenced, domain.ActorSystem, "system", "系统", "静默到期自动恢复", nil)
		s.recordAudit(ctx, alert.ID, "system", AuditUnsilence, map[string]any{"reason": "silence_expired"})
		restored++
	}
	return restored, nil
}

// SilenceExpiryWorker 周期扫描到期静默并恢复（W4c）。
// 单实例部署默认启用，显式配置 false 关闭；多实例/水平扩展只应保留一个后台 worker 实例（与 AlertSyncWorker 同约束）。
type SilenceExpiryWorker struct {
	alerts       *AlertService
	scanInterval time.Duration
	wg           sync.WaitGroup
	cancel       context.CancelFunc
}

// NewSilenceExpiryWorker 构造 worker；scanInterval<=0 时默认 60 秒。
func NewSilenceExpiryWorker(alerts *AlertService, scanInterval time.Duration) *SilenceExpiryWorker {
	if scanInterval <= 0 {
		scanInterval = 60 * time.Second
	}
	return &SilenceExpiryWorker{alerts: alerts, scanInterval: scanInterval}
}

// Start 启动单 goroutine 扫描循环。
func (w *SilenceExpiryWorker) Start(parent context.Context) {
	if w == nil || w.alerts == nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	w.cancel = cancel
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		ticker := time.NewTicker(w.scanInterval)
		defer ticker.Stop()
		w.tick(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.tick(ctx)
			}
		}
	}()
}

func (w *SilenceExpiryWorker) tick(ctx context.Context) {
	restored, err := w.alerts.ExpireSilences(ctx, time.Now())
	if err != nil {
		logger.From(ctx).Warn("silence expiry scan failed", logger.Error(err))
		return
	}
	if restored > 0 {
		logger.From(ctx).Info("silence expiry restored alerts", logger.Int("restored", restored))
	}
}

// WaitContext 停止并等待退出；超时返回 false。
func (w *SilenceExpiryWorker) WaitContext(ctx context.Context) bool {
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
