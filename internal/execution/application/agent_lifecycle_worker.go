package application

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// AgentLifecycleWorker 执行代理生命周期 worker（批次 3.4b）：
//  1. 心跳超时 online→offline（agent 掉线可感知）；
//  2. active 租约过期回收：step 回 pending、task dispatch 回 pending 等待重派、agent slots 回收。
//
// 诚实边界（契约登记）：重派意味着命令可能被重复执行（崩溃恢复语义经用户确认）；
// 终态任务/终态步骤只清理租约不改动；agent slots 计数为尽力修复（floor 0）。
// 单实例部署默认启用；多实例/水平扩展只应保留一个后台 worker 实例（execution.lifecycle_worker_enabled，与 alert_sync 口径一致）。
type AgentLifecycleWorker struct {
	agents       domain.AgentRepository
	leases       domain.LeaseRepository
	tasks        domain.TaskRepository
	steps        domain.StepRepository
	audit        AuditRecorder
	offlineAfter time.Duration
	interval     time.Duration
	now          func() time.Time

	wg sync.WaitGroup
}

func NewAgentLifecycleWorker(
	agents domain.AgentRepository,
	leases domain.LeaseRepository,
	tasks domain.TaskRepository,
	steps domain.StepRepository,
	audit AuditRecorder,
	offlineAfter, interval time.Duration,
) *AgentLifecycleWorker {
	if offlineAfter <= 0 {
		offlineAfter = 180 * time.Second
	}
	if interval <= 0 {
		interval = 60 * time.Second
	}
	return &AgentLifecycleWorker{
		agents: agents, leases: leases, tasks: tasks, steps: steps, audit: audit,
		offlineAfter: offlineAfter, interval: interval, now: time.Now,
	}
}

// Start 后台周期运行；ctx 取消后退出（配合 rootCtx 关闭序列）。
func (w *AgentLifecycleWorker) Start(ctx context.Context) {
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
					logger.From(ctx).Warn("agent lifecycle scan failed", logger.Error(err))
				}
			}
		}
	}()
}

// WaitContext 等待后台 goroutine 退出（关闭流程使用）。
func (w *AgentLifecycleWorker) WaitContext(ctx context.Context) {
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

// RunOnce 执行一轮扫描；逐项失败记 warn 不中断整轮，最后返回首个错误。
func (w *AgentLifecycleWorker) RunOnce(ctx context.Context) error {
	var firstErr error
	if err := w.offlineStaleAgents(ctx); err != nil {
		firstErr = err
	}
	if err := w.reapExpiredLeases(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

func (w *AgentLifecycleWorker) offlineStaleAgents(ctx context.Context) error {
	if w.agents == nil {
		return nil
	}
	agents, err := w.agents.ListOnlineEnabled(ctx)
	if err != nil {
		return err
	}
	now := w.now()
	cutoff := now.Add(-w.offlineAfter)
	for i := range agents {
		agent := agents[i]
		stale := agent.LastHeartbeat == nil || agent.LastHeartbeat.Before(cutoff)
		if !stale {
			continue
		}
		agent.Status = domain.AgentOffline
		agent.UpdatedAt = now
		if err := w.agents.Update(ctx, &agent); err != nil {
			logger.From(ctx).Warn("agent offline transition failed",
				logger.String("agent_id", agent.AgentID), logger.Error(err))
			continue
		}
		w.recordAudit(ctx, agent.AgentID, "agent_offline", map[string]any{
			"agent_id": agent.AgentID, "medium_id": agent.MediumID,
			"offline_after_seconds": int(w.offlineAfter.Seconds()),
		})
	}
	return nil
}

func (w *AgentLifecycleWorker) reapExpiredLeases(ctx context.Context) error {
	if w.leases == nil || w.tasks == nil || w.steps == nil {
		return nil
	}
	now := w.now()
	expired, err := w.leases.ListExpiredActive(ctx, now)
	if err != nil {
		return err
	}
	for i := range expired {
		lease := expired[i]
		if err := w.reapOneLease(ctx, &lease, now); err != nil {
			logger.From(ctx).Warn("lease reap failed",
				logger.String("lease_id", lease.LeaseID), logger.Error(err))
		}
	}
	return nil
}

// reapOneLease 回收单个过期租约：终态任务/步骤只清理租约；
// 进行中的步骤回 pending 等待重派（命令可能被重复执行——契约登记）。
func (w *AgentLifecycleWorker) reapOneLease(ctx context.Context, lease *domain.ExecutionLease, now time.Time) error {
	task, taskErr := w.tasks.GetByID(ctx, lease.TaskID)
	taskTerminal := taskErr != nil || task.Status.IsTerminal()

	// 批次 J3 原子条件回收：扫描-更新窗口内被 agent 续期（或已被结果回传释放）的
	// 租约在此零行命中——跳过全部复位簿记，绝不覆盖有效续期（对称竞态加固，契约 §7.2）。
	released, err := w.leases.ReleaseIfExpired(ctx, lease.LeaseID, now, now)
	if err != nil {
		return err
	}
	if !released {
		return nil
	}
	lease.Status = domain.LeaseReleased
	lease.ReleasedAt = &now
	lease.UpdatedAt = now

	if taskTerminal {
		w.recordAudit(ctx, lease.TaskID, "lease_expired", map[string]any{
			"lease_id": lease.LeaseID, "step_id": lease.StepID, "agent_id": lease.AgentID,
			"cleanup_only": true,
		})
		return nil
	}

	// 步骤复位：仅 running 步骤回 pending（pending 步骤本就等待调度）。
	steps, err := w.steps.ListByTaskID(ctx, task.ID)
	if err != nil {
		return err
	}
	for i := range steps {
		step := &steps[i]
		if step.ID != lease.StepID {
			continue
		}
		if step.Status == domain.StepRunning {
			step.Status = domain.StepPending
			step.StartedAt = nil
			step.UpdatedAt = now
			if err := w.steps.Update(ctx, step); err != nil {
				return err
			}
		}
		break
	}

	// 任务复位：leased → pending 使任务重新可调度；清空租约绑定。
	if task.DispatchStatus == domain.DispatchLeased {
		task.DispatchStatus = domain.DispatchPending
	}
	if strings.TrimSpace(task.LeaseID) == lease.LeaseID {
		task.LeaseID = ""
		task.AgentID = ""
	}
	task.UpdatedAt = now
	if err := w.tasks.Update(ctx, task); err != nil {
		return err
	}

	// agent slots 尽力回收（floor 0；agent 可能已不存在）。
	if w.agents != nil {
		if agent, agentErr := w.agents.GetByID(ctx, lease.AgentID); agentErr == nil && agent != nil {
			if agent.RunningTasks > 0 {
				agent.RunningTasks--
			}
			agent.FreeSlots++
			agent.UpdatedAt = now
			if err := w.agents.Update(ctx, agent); err != nil {
				logger.From(ctx).Warn("agent slot reclaim failed",
					logger.String("agent_id", lease.AgentID), logger.Error(err))
			}
		}
	}

	w.recordAudit(ctx, lease.TaskID, "lease_expired", map[string]any{
		"lease_id": lease.LeaseID, "step_id": lease.StepID, "agent_id": lease.AgentID,
		"redispatched": true,
	})
	return nil
}

func (w *AgentLifecycleWorker) recordAudit(ctx context.Context, resourceID, action string, payload map[string]any) {
	if w.audit == nil {
		return
	}
	if err := w.audit.Record(ctx, AuditRecord{
		ResourceType: "execution", ResourceID: resourceID, Action: AuditAction(action), UserID: "",
		Payload: payload,
	}); err != nil && !errors.Is(err, domain.ErrNotFound) {
		logger.From(ctx).Warn("lifecycle audit write failed", logger.Error(err))
	}
}
