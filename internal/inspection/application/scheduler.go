package application

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/734965549/aiops/internal/inspection/domain"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/robfig/cron/v3"
)

// cron 激活窗口迭代上限：防止异常稀疏/密集表达式导致扫描退化为长时间计算。
const schedulerMaxWindowIterations = 600

// SchedulerWorker 消费策略 schedule 字段的后台调度器。
// 语义对齐系统 cron：窗口内至多触发一次、停机期间错过的激活不补跑（at-most-once）。
// 防重依赖两层：本地 in-flight 去重 + 仓储行去重（同激活已存在 scheduled 运行则跳过）。
// 单实例部署默认启用；多实例/水平扩展只应保留一个后台 worker 实例（与 alert_sync worker 口径一致）。
type SchedulerWorker struct {
	policies domain.PolicyRepository
	runs     domain.RunRepository
	trigger  *RunService

	mu       sync.Mutex
	inflight map[string]bool
	cronRefs map[string]cron.Schedule
	wg       sync.WaitGroup
}

// NewSchedulerWorker 构造调度器；trigger 为执行手动/定时运行共用的 RunService。
func NewSchedulerWorker(policies domain.PolicyRepository, runs domain.RunRepository, trigger *RunService) *SchedulerWorker {
	return &SchedulerWorker{
		policies: policies, runs: runs, trigger: trigger,
		inflight: make(map[string]bool), cronRefs: make(map[string]cron.Schedule),
	}
}

// Start 启动周期扫描 goroutine；ctx 取消后停止扫描，已在执行的运行由 Wait 等待。
func (w *SchedulerWorker) Start(ctx context.Context, interval time.Duration) {
	if w == nil || w.policies == nil || w.runs == nil || w.trigger == nil {
		return
	}
	if interval <= 0 {
		interval = time.Minute
	}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		lastTick := time.Now().UTC()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				w.scan(ctx, lastTick, now.UTC())
				lastTick = now.UTC()
			}
		}
	}()
}

// Wait 等待扫描 goroutine 与在途运行全部结束，供进程关闭时调用。
func (w *SchedulerWorker) Wait() {
	if w == nil {
		return
	}
	w.wg.Wait()
}

// WaitContext 带超时等待结束；返回 true 表示已全部收尾。
func (w *SchedulerWorker) WaitContext(ctx context.Context) bool {
	if w == nil {
		return true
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

// scan 对窗口 (lastTick, now] 内到期的策略逐一检查并触发。
func (w *SchedulerWorker) scan(ctx context.Context, lastTick, now time.Time) {
	enabled := true
	policies, err := w.policies.List(ctx, domain.PolicyFilter{Enabled: &enabled, Limit: 500})
	if err != nil {
		logger.From(ctx).Warn("inspection scheduler list policies failed", logger.Error(err))
		return
	}
	for i := range policies {
		policy := &policies[i]
		if policy.Deleted {
			continue
		}
		spec := strings.TrimSpace(policy.Schedule)
		if spec == "" {
			continue
		}
		activation, ok := w.latestActivation(ctx, spec, lastTick, now, policy.PolicyID)
		if !ok {
			continue
		}
		if w.alreadyRan(ctx, policy.PolicyID, activation) {
			continue
		}
		if !w.markInflight(policy.PolicyID) {
			continue
		}
		w.wg.Add(1)
		go func(policyID string) {
			defer w.wg.Done()
			defer w.clearInflight(policyID)
			// ctx 为调度器根 context：进程关闭时取消传播进在途巡检，
			// 证据采集失败收尾为 partial/failed 终态，Wait 等待落库完成。
			if _, err := w.trigger.TriggerRun(ctx, Actor{}, policyID, domain.TriggerScheduled); err != nil {
				logger.From(ctx).Warn("inspection scheduled run failed",
					logger.String("policy_id", policyID), logger.Error(err))
			}
		}(policy.PolicyID)
	}
}

// latestActivation 计算窗口 (lastTick, now] 内最后一次激活时间；无激活或表达式非法返回 false。
func (w *SchedulerWorker) latestActivation(ctx context.Context, spec string, lastTick, now time.Time, policyID string) (time.Time, bool) {
	sched, err := w.parseCron(spec)
	if err != nil {
		logger.From(ctx).Warn("inspection scheduler invalid cron spec, skipping policy",
			logger.String("policy_id", policyID), logger.String("schedule", spec), logger.Error(err))
		return time.Time{}, false
	}
	var latest time.Time
	cursor := sched.Next(lastTick)
	for i := 0; i < schedulerMaxWindowIterations && !cursor.After(now); i++ {
		latest = cursor
		cursor = sched.Next(cursor)
	}
	if latest.IsZero() {
		return time.Time{}, false
	}
	return latest, true
}

// parseCron 解析并缓存标准 5 段 cron 表达式。
func (w *SchedulerWorker) parseCron(spec string) (cron.Schedule, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if sched, ok := w.cronRefs[spec]; ok {
		return sched, nil
	}
	sched, err := cron.ParseStandard(spec)
	if err != nil {
		return nil, err
	}
	w.cronRefs[spec] = sched
	return sched, nil
}

// alreadyRan 检查激活时间之后是否已存在 scheduled 运行（多实例/重启去重）。
func (w *SchedulerWorker) alreadyRan(ctx context.Context, policyID string, activation time.Time) bool {
	runs, err := w.runs.List(ctx, domain.RunFilter{
		PolicyID: policyID, TriggerType: string(domain.TriggerScheduled), Limit: 1,
	})
	if err != nil {
		// 查询失败时保守跳过本轮，避免重复触发；下一分钟窗口再次尝试。
		logger.From(ctx).Warn("inspection scheduler dedup check failed, skipping activation",
			logger.String("policy_id", policyID), logger.Error(err))
		return true
	}
	if len(runs) == 0 {
		return false
	}
	return !runs[0].CreatedAt.Before(activation)
}

func (w *SchedulerWorker) markInflight(policyID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.inflight[policyID] {
		return false
	}
	w.inflight[policyID] = true
	return true
}

func (w *SchedulerWorker) clearInflight(policyID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.inflight, policyID)
}
