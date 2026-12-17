package application

import (
	"context"
	"sync"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// DBExecWorker 批次 12：database_readonly 平台直连只读 SQL 执行 worker。
//
// 执行模型与 kubeexec 同构（同步流式）：无厂商工单可轮询——worker 对选中步骤
// 起 goroutine 持有数据库连接，结果集行级流式泵入步骤日志（三层类型感知脱敏
// 先于行级双层脱敏——内层 DBMS 原生值已脱敏，外层 step/spec redaction 叠加
// 与 agent 路径同语义）。唯一差异：连接持有期通常秒级而非分钟级。
//
// 复用不变量（与 cloudrun/kubeexec 同）：无 lease 行——dispatch_status 恒 pending，
// "任务无 running 步骤"为防重前提；崩溃窗口=goroutine 蒸发而数据库侧查询可能
// 继续运行至 statement_timeout 自杀（数据库层 backstop 的回收价值），
// 兜底扫描按 timeout*2+300s 预算收敛判失败。
//
// 诚实边界（契约登记）：
//   - 单实例部署默认启用；多实例/水平扩展只应保留一个后台 worker 实例（execution.dbexec_worker_enabled）；
//   - 查询结果本身即敏感数据——三层截断+类型感知脱敏是硬边界不是可选项；
//   - 平台强制是第二道防线，DBA 配发只读角色账号仍是第一道（纵深）。
type DBExecWorker struct {
	dispatch     *DispatchService
	mediums      domain.MediumRepository
	adapterTasks domain.AdapterDispatchRepository
	client       DBExecClient
	creds        DBCredentialResolver
	audit        AuditRecorder

	interval time.Duration
	now      func() time.Time

	rootCtx    context.Context
	cancelRoot context.CancelFunc
	wg         sync.WaitGroup

	mu       sync.Mutex
	inflight map[string]bool // step_id → executing
}

func NewDBExecWorker(
	dispatch *DispatchService,
	mediums domain.MediumRepository,
	client DBExecClient,
	creds DBCredentialResolver,
	audit AuditRecorder,
	interval time.Duration,
) *DBExecWorker {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	return &DBExecWorker{
		dispatch: dispatch, mediums: mediums, client: client, creds: creds, audit: audit,
		interval: interval, now: time.Now, inflight: map[string]bool{},
	}
}

// SetAdapterTasks 装配层注入 adapter 调度查询端口（与 cloudrun/kubeexec 同范式）。
func (w *DBExecWorker) SetAdapterTasks(repo domain.AdapterDispatchRepository) {
	w.adapterTasks = repo
}

// Start 后台周期运行；派生 root ctx 供执行 goroutine 挂接——关闭时级联取消。
func (w *DBExecWorker) Start(ctx context.Context) {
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
					logger.From(ctx).Warn("dbexec worker scan failed", logger.Error(err))
				}
			}
		}
	}()
}

// WaitContext 等待后台 goroutine 与在途执行退出（关闭流程使用——
// 等待落账：连接中断但终态必须写入，否则步骤滞留 running 至 sweep 预算）。
func (w *DBExecWorker) WaitContext(ctx context.Context) {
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

// RunOnce 单轮扫描：逐 database_readonly 启用介体，先派单执行后扫崩溃收敛。
func (w *DBExecWorker) RunOnce(ctx context.Context) error {
	if w == nil || w.dispatch == nil || w.adapterTasks == nil || w.client == nil || w.creds == nil {
		return nil
	}
	enabled := true
	mediums, err := w.mediums.List(ctx, domain.MediumFilter{
		Enabled: &enabled, MediumType: string(domain.MediumDBReadonly), Limit: 100,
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

func (w *DBExecWorker) markInflight(stepID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.inflight[stepID] {
		return false
	}
	w.inflight[stepID] = true
	return true
}

func (w *DBExecWorker) clearInflight(stepID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.inflight, stepID)
}
