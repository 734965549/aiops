package application

import (
	"context"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// 服务名-工作负载机器观测绑定扫描（证据完备性 P1-3，adr 决策 7）。
//
// 扫描器由装配层适配观测后端（当前 SigNoz k8sattributes 资源属性），asset 只负责把观测沉淀为绑定。
// 绑定与人工维护的 observability_service_names 别名分开存放，不覆盖别名。

// ServiceWorkloadScanner 扫描窗口内 service.name 与 k8s 工作负载属性的观测。
type ServiceWorkloadScanner interface {
	ScanServiceWorkloads(ctx context.Context, window time.Duration) ([]domain.ObservedServiceWorkload, error)
}

// ServiceBindingScanSummary 汇总一轮扫描。
type ServiceBindingScanSummary struct {
	Observed int // 扫描到的观测组数
	Bindable int // 具备 service.name + 命名空间 + 工作负载的观测组数
	Missing  int // 缺 k8s 工作负载属性的观测组数（k8sattributes 缺失或非容器进程）
	Recorded int // 实际 upsert 的绑定行数
}

// ServiceBindingService 把扫描到的观测沉淀为绑定并按保留期清理。
type ServiceBindingService struct {
	scanner   ServiceWorkloadScanner
	bindings  domain.ServiceWorkloadBindingRepository
	window    time.Duration
	retention time.Duration
	now       func() time.Time
}

func NewServiceBindingService(scanner ServiceWorkloadScanner, bindings domain.ServiceWorkloadBindingRepository, window, retention time.Duration) *ServiceBindingService {
	if window <= 0 {
		window = time.Hour
	}
	if retention <= 0 {
		retention = 14 * 24 * time.Hour
	}
	return &ServiceBindingService{scanner: scanner, bindings: bindings, window: window, retention: retention, now: time.Now}
}

// ScanOnce 执行一轮扫描。扫描失败不写任何绑定；返回的汇总里 Missing>0 且 Bindable==0 即 k8sattributes 缺失的信号。
func (s *ServiceBindingService) ScanOnce(ctx context.Context) (ServiceBindingScanSummary, error) {
	summary := ServiceBindingScanSummary{}
	if s == nil || s.scanner == nil || s.bindings == nil {
		return summary, nil
	}
	observations, err := s.scanner.ScanServiceWorkloads(ctx, s.window)
	if err != nil {
		return summary, err
	}
	summary.Observed = len(observations)
	for _, observation := range observations {
		if observation.Bindable() {
			summary.Bindable++
		} else {
			summary.Missing++
		}
	}
	recorded, err := s.bindings.RecordObservations(ctx, observations, s.now().UTC())
	summary.Recorded = recorded
	return summary, err
}

// Purge 删除超过保留期仍未被观测到的绑定（工作负载已下线或改名）。
func (s *ServiceBindingService) Purge(ctx context.Context) (int64, error) {
	if s == nil || s.bindings == nil {
		return 0, nil
	}
	return s.bindings.PurgeBefore(ctx, s.now().Add(-s.retention))
}

// ServiceBindingWorker 周期扫描 worker：config-gated 默认关闭，多实例只应单实例启用。
type ServiceBindingWorker struct {
	service *ServiceBindingService
}

func NewServiceBindingWorker(service *ServiceBindingService) *ServiceBindingWorker {
	return &ServiceBindingWorker{service: service}
}

// Start 立即扫描一轮后按 interval 周期执行；每小时清理一次过期绑定。ctx 取消即退出。
func (w *ServiceBindingWorker) Start(ctx context.Context, interval time.Duration) {
	if w == nil || w.service == nil || interval <= 0 {
		return
	}
	w.runOnce(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	lastPurge := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.runOnce(ctx)
			if time.Since(lastPurge) >= time.Hour {
				lastPurge = time.Now()
				if purged, err := w.service.Purge(ctx); err != nil {
					logger.From(ctx).Warn("service binding purge failed", logger.Error(err))
				} else if purged > 0 {
					logger.From(ctx).Info("service binding purged stale bindings", logger.Int("purged", int(purged)))
				}
			}
		}
	}
}

func (w *ServiceBindingWorker) runOnce(ctx context.Context) {
	summary, err := w.service.ScanOnce(ctx)
	if err != nil {
		logger.From(ctx).Warn("service binding scan failed", logger.Error(err))
		return
	}
	if summary.Observed == 0 {
		return
	}
	logger.From(ctx).Info("service binding scan cycle done",
		logger.Int("observed", summary.Observed), logger.Int("bindable", summary.Bindable),
		logger.Int("missing_k8s_attributes", summary.Missing), logger.Int("recorded", summary.Recorded))
}
