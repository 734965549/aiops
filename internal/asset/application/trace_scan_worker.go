package application

import (
	"context"
	"time"

	"github.com/734965549/aiops/pkg/logger"
)

// TraceDependencyScanPort trace 依赖证据扫描端口（批次 X5b）——asset 定义，
// observability 扫描服务经装配层适配实现（方向与通知/日志采集先例一致：
// observability 不感知 CMDB 候选业务）。
type TraceDependencyScanPort interface {
	// ScanOnce 执行一轮扫描，返回窗口内 db.system+server.address 双非空的 span 观测。
	// 观测的 ServerAddress 只用于内存内命中解析，不落日志/审计明文。
	ScanOnce(ctx context.Context, windowSeconds int64, perAccountLimit int) ([]ObservedTraceDependencyInput, error)
}

// TraceDependencyScanWorker 周期扫描 worker（批次 X5b，adr 步骤 6）。
// config-gated 默认关闭——多实例部署只应单实例启用（契约登记）。
type TraceDependencyScanWorker struct {
	scanner       TraceDependencyScanPort
	recorder      *DependencyCandidateService
	windowSeconds int64
	perAcctLimit  int
}

func NewTraceDependencyScanWorker(scanner TraceDependencyScanPort, recorder *DependencyCandidateService, windowSeconds int64, perAccountLimit int) *TraceDependencyScanWorker {
	if windowSeconds <= 0 {
		windowSeconds = 900
	}
	return &TraceDependencyScanWorker{scanner: scanner, recorder: recorder, windowSeconds: windowSeconds, perAcctLimit: perAccountLimit}
}

// Start 周期扫描循环：立即执行一轮后按 interval  ticking；ctx 取消即退出。
func (w *TraceDependencyScanWorker) Start(ctx context.Context, interval time.Duration) {
	if w == nil || w.scanner == nil || w.recorder == nil || interval <= 0 {
		return
	}
	w.scanAndRecord(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.scanAndRecord(ctx)
		}
	}
}

func (w *TraceDependencyScanWorker) scanAndRecord(ctx context.Context) {
	observations, err := w.scanner.ScanOnce(ctx, w.windowSeconds, w.perAcctLimit)
	if err != nil {
		logger.From(ctx).Warn("trace dependency scan failed", logger.Error(err))
		return
	}
	created := 0
	for _, obs := range observations {
		ok, recErr := w.recorder.RecordObservedTraceDependency(ctx, obs)
		if recErr != nil {
			logger.From(ctx).Warn("record trace dependency observation failed", logger.Error(recErr))
			continue
		}
		if ok {
			created++
		}
	}
	if len(observations) > 0 {
		logger.From(ctx).Info("trace dependency scan cycle done",
			logger.Int("observations", len(observations)), logger.Int("candidates_created", created))
	}
	// 步骤 14.2：每轮扫描后推进观测型自动确认（≥2 轮且间隔 >1h、两端唯一 → T3 ai_auto）。
	autoConfirm := w.recorder.AutoConfirmObservedDependencies(ctx, Actor{UserID: "system-trace-scan"}, time.Hour)
	if autoConfirm.Confirmed > 0 {
		logger.From(ctx).Info("observed dependency auto confirm done",
			logger.Int("confirmed", autoConfirm.Confirmed),
			logger.Int("relations_created", autoConfirm.RelationsCreated))
	}
}
