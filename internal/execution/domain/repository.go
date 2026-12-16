package domain

import (
	"context"
	"time"
)

// TaskFilter 列表过滤。
type TaskFilter struct {
	Statuses   []TaskStatus
	SourceType string
	SourceID   string
	Keyword    string
	// Environment 全局维度过滤（adr-global-context-switcher 决策 1.2）：
	// 精确匹配任务环境字段；注意执行任务的 environment 是介体/目标基础设施语义，
	// 作为业务环境近似值使用（契约如实注明）。
	Environment string
	// ScopeCreator/ScopeOwnerTeams 数据范围过滤（批次 Z4b，批次 G3 调整）：ScopeCreator 非空即启用。
	// 可见语义 = source_type<>'alert'（非告警来源全员可见，G3 决策）
	// OR 本人创建（created_by）OR source_type=alert 且告警在 owner_team 派生链内；
	// ScopeOwnerTeams 为空时告警腿不成立（仅非 team 范围用户）。
	ScopeCreator    string
	ScopeOwnerTeams []string
	Limit           int
	Offset          int
}

// TaskRepository 任务仓储。
type TaskRepository interface {
	Create(ctx context.Context, task *Task) error
	Update(ctx context.Context, task *Task) error
	UpdateStatusIf(ctx context.Context, taskID string, fromStatus, toStatus TaskStatus, mutator func(*Task)) (*Task, error)
	GetByID(ctx context.Context, taskID string) (*Task, error)
	List(ctx context.Context, filter TaskFilter) ([]Task, error)
	Count(ctx context.Context, filter TaskFilter) (int64, error)
	// VisibleForUser 单任务数据范围判定（批次 Z4b 详情对象级，批次 G3 调整）：
	// 与列表过滤同一谓词——非告警来源全员可见，告警来源需本人创建或 alert 派生链命中。
	VisibleForUser(ctx context.Context, taskID, userID string, ownerTeams []string) (bool, error)
}

// RollbackTransactor 回滚编排的事务性持久化端口（批次 8）。
// 独立于 TaskRepository 保持接口精益：仅回滚发起/放弃需要步骤物化/清理与
// CAS 流转的原子组合；生产实现为同一 postgres TaskRepository，装配层 setter 注入。
type RollbackTransactor interface {
	CreateStepsAndTransition(ctx context.Context, taskID string, steps []Step, fromStatus, toStatus TaskStatus, mutator func(*Task)) (*Task, error)
	DeletePendingStepsAndTransition(ctx context.Context, taskID string, phase StepPhase, fromStatus, toStatus TaskStatus, mutator func(*Task)) (*Task, error)
}

// TaskCreator 原子创建任务及其步骤。
type TaskCreator interface {
	CreateWithSteps(ctx context.Context, task *Task, steps []Step) error
}

// MediumOverrideTransactor 确认时介体覆盖的事务性持久化端口（批次 J4）。
// 独立于 TaskRepository 保持接口精益（RollbackTransactor 同先例）：
// 步骤 medium_id（批次 13 起为路由事实）与任务 medium_id+状态 CAS 必须同生共死——
// 分步写入的崩溃窗口会导致任务展示介体与实际派发介体背离。
type MediumOverrideTransactor interface {
	UpdateStepMediumAndTransition(ctx context.Context, taskID, stepID, mediumID string, fromStatus, toStatus TaskStatus, mutator func(*Task)) (*Task, error)
}

// StepRepository 步骤仓储。
type StepRepository interface {
	Create(ctx context.Context, step *Step) error
	Update(ctx context.Context, step *Step) error
	ListByTaskID(ctx context.Context, taskID string) ([]Step, error)
	// MarkRunningCAS 并行派单去重命门（批次 13）：pending→running 条件更新，
	// 返回 true=本调用方赢得派发权。竞拾同一步骤的并发调用仅一者胜。
	MarkRunningCAS(ctx context.Context, stepID string, startedAt time.Time) (bool, error)
	// MarkRunningWithCap 带并发上限的认领（批次 L5f）：在 CAS 之上要求本任务本相位
	// running 步骤数 < maxParallel，且计数+置位对并发认领方原子（任务行锁，跨进程安全）。
	// maxParallel<=0 退化为 MarkRunningCAS；false 同时覆盖"他人已认领"与"并发度已满"。
	MarkRunningWithCap(ctx context.Context, taskID string, phase StepPhase, stepID string, startedAt time.Time, maxParallel int) (bool, error)
}

// StepRetryTransactor 失败步骤手动重试的事务性持久化端口（批次 L5d）。
// 独立于 TaskRepository 保持接口精益（RollbackTransactor 同先例）：步骤复位与
// 任务 failed→running 复活必须原子——任一半失败都会留下无法自愈的撕裂状态。
type StepRetryTransactor interface {
	ResetStepAndTransition(ctx context.Context, taskID string, step Step, fromStatus, toStatus TaskStatus, mutator func(*Task)) (*Task, error)
}

// MediumFilter 介体列表过滤。
type MediumFilter struct {
	Enabled     *bool
	Environment string
	MediumType  string
	Keyword     string
	Limit       int
	Offset      int
}

// MediumRepository 执行介体仓储。
type MediumRepository interface {
	Create(ctx context.Context, medium *ExecutionMedium) error
	Update(ctx context.Context, medium *ExecutionMedium) error
	GetByID(ctx context.Context, mediumID string) (*ExecutionMedium, error)
	List(ctx context.Context, filter MediumFilter) ([]ExecutionMedium, error)
	Count(ctx context.Context, filter MediumFilter) (int64, error)
}

// CommandSpecRepository 命令规格仓储。
type CommandSpecRepository interface {
	Create(ctx context.Context, spec *CommandSpec) error
	Update(ctx context.Context, spec *CommandSpec) error
	GetByID(ctx context.Context, commandSpecID string) (*CommandSpec, error)
	List(ctx context.Context, enabled *bool, limit, offset int) ([]CommandSpec, error)
	Count(ctx context.Context, enabled *bool) (int64, error)
}

// AgentRepository 执行代理仓储。
type AgentRepository interface {
	Create(ctx context.Context, agent *ExecutionAgent) error
	Update(ctx context.Context, agent *ExecutionAgent) error
	GetByID(ctx context.Context, agentID string) (*ExecutionAgent, error)
	GetByTokenHash(ctx context.Context, tokenHash string) (*ExecutionAgent, error)
	ListByMedium(ctx context.Context, mediumID string) ([]ExecutionAgent, error)
	// ListOnlineEnabled 返回 status=online 且未禁用的 agent（生命周期 worker 心跳超时检测用）。
	ListOnlineEnabled(ctx context.Context) ([]ExecutionAgent, error)
	// List 用户侧管理列表（批次 3.4c）。
	List(ctx context.Context, filter AgentFilter) ([]ExecutionAgent, error)
	Count(ctx context.Context, filter AgentFilter) (int64, error)
}

// AgentFilter 代理列表过滤。
type AgentFilter struct {
	MediumID string
	Status   string
	Keyword  string
	Limit    int
	Offset   int
}

// LeaseRepository 租约仓储。
type LeaseRepository interface {
	Create(ctx context.Context, lease *ExecutionLease) error
	Update(ctx context.Context, lease *ExecutionLease) error
	GetByID(ctx context.Context, leaseID string) (*ExecutionLease, error)
	GetActiveByTask(ctx context.Context, taskID string) (*ExecutionLease, error)
	// ListExpiredActive 返回 status=active 且 expires_at <= now 的租约（回收重派用）。
	ListExpiredActive(ctx context.Context, now time.Time) ([]ExecutionLease, error)
	// RenewActive 原子条件续期（批次 J3）：仅当租约仍 active 且未过期（expires_at > now）
	// 才把 expires_at 推进到 newExpiresAt；返回 false 表示租约已回收/释放/过期——
	// 续租绝不能复活已被生命周期 worker 回收的租约（防双 agent 持约执行）。
	RenewActive(ctx context.Context, leaseID string, newExpiresAt, now time.Time) (bool, error)
	// ReleaseIfExpired 原子条件回收（批次 J3 对称加固）：仅当租约仍 active 且已过期
	// （expires_at <= now）才置 released；返回 false 表示租约已被续期/释放——
	// 回收绝不能覆盖扫描后已被 agent 续期的租约（消除扫描-更新窗口的误回收）。
	ReleaseIfExpired(ctx context.Context, leaseID string, releasedAt, now time.Time) (bool, error)
}

// LogStreamRepository 日志流仓储。
type LogStreamRepository interface {
	Create(ctx context.Context, entry *LogStreamEntry) error
	ListByTaskStep(ctx context.Context, taskID, stepID string) ([]LogStreamEntry, error)
}

// AgentTaskRepository 代理任务查询扩展。
type AgentTaskRepository interface {
	TaskRepository
	// FindTasksWithStepsOnMedium 步骤驱动发现（批次 13）：存在该介体指定状态步骤
	// 且任务处于可调度状态的任务集，FIFO 序。步骤介体即路由事实，不过滤任务级模式/介质。
	// stepStatus=pending 供派单发现；running 供平台轮询段发现在途任务。
	FindTasksWithStepsOnMedium(ctx context.Context, mediumID string, stepStatus StepStatus, limit int) ([]Task, error)
}

// AgentTokenRepository 批次 10：agent token 清单持久化。
// 独立于 AgentRepository 保持接口精益——鉴权/轮换/吊销是唯一消费者。
type AgentTokenRepository interface {
	Create(ctx context.Context, token *AgentToken) error
	Update(ctx context.Context, token *AgentToken) error
	GetByTokenHash(ctx context.Context, tokenHash string) (*AgentToken, error)
	ListByAgent(ctx context.Context, agentID string) ([]AgentToken, error)
}

// AdapterDispatchRepository 平台直连（adapter 模式）任务调度查询端口（批次 9）。
// 独立于 TaskRepository 保持接口精益：仅 cloudrun worker 需要，生产实现为同一
// postgres TaskRepository，装配层 setter 注入（与 RollbackTransactor 同范式）。
type AdapterDispatchRepository interface {
	// FindTasksWithStepsOnMedium 步骤驱动发现（批次 13）——语义同 AgentTaskRepository 同名方法。
	FindTasksWithStepsOnMedium(ctx context.Context, mediumID string, stepStatus StepStatus, limit int) ([]Task, error)
}
