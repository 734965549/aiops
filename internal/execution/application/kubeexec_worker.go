package application

import (
	"context"
	"sync"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// KubeExecWorker 批次 11：kubernetes_pod 平台直连执行 worker。
//
// 执行模型与 cloudrun 的根本差异：k8s exec 是同步流式协议——无厂商工单可轮询，
// worker 对选中步骤起 goroutine 持有 WebSocket 流，stdout/stderr 帧实时泵入
// 步骤日志（经 step+spec 双层脱敏，与 agent 路径同语义），流终态即步骤终态。
//
// 复用不变量（与 cloudrun 同）：无 lease 行——dispatch_status 恒 pending，
// "任务无 running 步骤"为防重提前提；崩溃窗口=goroutine 蒸发而 k8s 侧命令
// 可能继续运行（孤儿执行如实登记），兜底扫描按 timeout*2+300s 预算收敛判失败。
//
// 诚实边界（契约登记）：
//   - 单实例部署默认启用；多实例/水平扩展只应保留一个后台 worker 实例（execution.kubeexec_worker_enabled）；
//   - pod 重建/死亡=流中断=步骤失败（k8s exec 无重连语义）；
//   - 断连不取消 pod 内命令（k8s exec 无服务端取消语义）。
type KubeExecWorker struct {
	dispatch     *DispatchService
	mediums      domain.MediumRepository
	adapterTasks domain.AdapterDispatchRepository
	client       KubeExecClient
	creds        KubeCredentialResolver
	audit        AuditRecorder

	interval time.Duration
	now      func() time.Time

	rootCtx    context.Context
	cancelRoot context.CancelFunc
	wg         sync.WaitGroup

	// inflight 防同一 worker 内重复起 goroutine（崩溃重启后由 running 状态天然去重）。
	mu       sync.Mutex
	inflight map[string]bool // step_id → executing
}

func NewKubeExecWorker(
	dispatch *DispatchService,
	mediums domain.MediumRepository,
	client KubeExecClient,
	creds KubeCredentialResolver,
	audit AuditRecorder,
	interval time.Duration,
) *KubeExecWorker {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	return &KubeExecWorker{
		dispatch: dispatch, mediums: mediums, client: client, creds: creds, audit: audit,
		interval: interval, now: time.Now, inflight: map[string]bool{},
	}
}

// SetAdapterTasks 装配层注入 adapter 调度查询端口（与 cloudrun 同范式）。
func (w *KubeExecWorker) SetAdapterTasks(repo domain.AdapterDispatchRepository) {
	w.adapterTasks = repo
}

// Start 后台周期运行；派生 root ctx 供执行 goroutine 挂接——关闭时联级取消。
func (w *KubeExecWorker) Start(ctx context.Context) {
	if w == nil {
		return
	}
	w.rootCtx, w.cancelRoot = context.WithCancel(context.Background())
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		defer w.cancelRoot()
		ticker := time.NewTicker(w.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := w.RunOnce(ctx); err != nil {
					logger.From(ctx).Warn("kubeexec worker scan failed", logger.Error(err))
				}
			}
		}
	}()
}

// WaitContext 等待后台 goroutine 与在途执行退出（关闭流程使用）。
func (w *KubeExecWorker) WaitContext(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(done)
	}()
	select {
	case <-ctx.Done():
	case <-done:
	}
}

// RunOnce 单轮扫描：逐 kubernetes_pod 启用介体，先派单执行后扫崩溃收敛。
func (w *KubeExecWorker) RunOnce(ctx context.Context) error {
	if w == nil || w.dispatch == nil || w.adapterTasks == nil || w.client == nil || w.creds == nil {
		return nil
	}
	enabled := true
	mediums, err := w.mediums.List(ctx, domain.MediumFilter{
		Enabled: &enabled, MediumType: string(domain.MediumK8sPod), Limit: 100,
	})
	if err != nil {
		return err
	}
	for i := range mediums {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		medium := &mediums[i]
		w.dispatchSegment(ctx, medium)
		w.sweepSegment(ctx, medium)
	}
	return nil
}

func (w *KubeExecWorker) markInflight(stepID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.inflight[stepID] {
		return false
	}
	w.inflight[stepID] = true
	return true
}

func (w *KubeExecWorker) clearInflight(stepID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.inflight, stepID)
}
