package application

import (
	"context"
	"sync"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// CloudRunWorker 批次 9：cloud_run_command 平台直连执行 worker。
//
// 执行模型：目标 ECS 实例无平台 agent；worker 轮询 adapter 模式任务，
// 提交段把步骤命令经 COC 预注册脚本下发到实例，轮询段对齐厂商工单状态并回写结果。
// 复用任务状态机/确认/审计/批次 8 回滚相位编排；无 lease 行——dispatch_status
// 恒 pending，"无 running 步骤"即提交前提，崩溃窗口退化为重提（与 agent 重派同语义）。
//
// 诚实边界（契约登记）：
//   - 单实例部署默认启用；多实例/水平扩展只应保留一个后台 worker 实例（execution.cloudrun_worker_enabled，与 lifecycle 口径一致）；
//   - 提交成功但落库崩溃的窗口会遗留厂商侧孤儿执行并重提（重复执行语义已登记）；
//   - 厂商状态对齐依赖 COC 自身超时，平台兜底预算=timeout*2+300s 超时判失败；
//   - 提交失败（凭据/API/参数）按步重试 maxSubmitAttempts 次后判步骤失败（fail-fast）。
type CloudRunWorker struct {
	dispatch     *DispatchService
	mediums      domain.MediumRepository
	adapterTasks domain.AdapterDispatchRepository
	coc          CloudRunClient
	creds        CloudCredentialResolver
	audit        AuditRecorder

	interval          time.Duration
	maxSubmitAttempts int
	pollLimit         int
	now               func() time.Time

	wg sync.WaitGroup
}

func NewCloudRunWorker(
	dispatch *DispatchService,
	mediums domain.MediumRepository,
	coc CloudRunClient,
	creds CloudCredentialResolver,
	audit AuditRecorder,
	interval time.Duration,
) *CloudRunWorker {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	return &CloudRunWorker{
		dispatch: dispatch, mediums: mediums, coc: coc, creds: creds, audit: audit,
		interval: interval, maxSubmitAttempts: 3, pollLimit: 50, now: time.Now,
	}
}

// SetAdapterTasks 装配层注入 adapter 调度查询端口（与 RollbackTransactor 同范式）。
func (w *CloudRunWorker) SetAdapterTasks(repo domain.AdapterDispatchRepository) {
	w.adapterTasks = repo
}

// Start 后台周期运行；ctx 取消后退出（配合 rootCtx 关闭序列）。
func (w *CloudRunWorker) Start(ctx context.Context) {
	if w == nil {
		return
	}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		ticker := time.NewTicker(w.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := w.RunOnce(ctx); err != nil {
					logger.From(ctx).Warn("cloudrun worker scan failed", logger.Error(err))
				}
			}
		}
	}()
}

// WaitContext 等待后台 goroutine 退出（关闭流程使用）。
func (w *CloudRunWorker) WaitContext(ctx context.Context) {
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

// RunOnce 单轮扫描：逐 cloud_run_command 启用的介体先提交后轮询。
func (w *CloudRunWorker) RunOnce(ctx context.Context) error {
	if w == nil || w.dispatch == nil || w.adapterTasks == nil || w.coc == nil || w.creds == nil {
		return apperr.New(apperr.CodeUnavailable, "cloudrun worker is not configured")
	}
	enabled := true
	mediums, err := w.mediums.List(ctx, domain.MediumFilter{
		Enabled: &enabled, MediumType: string(domain.MediumCloudRunCmd), Limit: 100,
	})
	if err != nil {
		return wrapExecError(err, "list cloudrun mediums failed")
	}
	for i := range mediums {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		w.submitSegment(ctx, &mediums[i])
		w.pollSegment(ctx, &mediums[i])
	}
	return nil
}
