package domain

import (
	"context"
	"time"
)

// AI 拓扑编织批次（adr-huawei-native-first-sync §3.5，W3）。
//
// 批次是编织审计的基本实体：输入规模、模型身份、token 成本、产出边分级统计全量登记；
// run_id 被编织边的 ai_run_id 引用，支撑按批次审计/回滚/decay 扫描。
// 状态机简单：running -> success | failed（无终态恢复——重跑即新批次）。

const (
	WeaveRunTriggerManual   = "manual"
	WeaveRunTriggerPeriodic = "periodic"
)

const (
	WeaveRunStatusRunning = "running"
	WeaveRunStatusSuccess = "success"
	WeaveRunStatusFailed  = "failed"
)

// IsWeaveRunTrigger 校验触发渠道。
func IsWeaveRunTrigger(value string) bool {
	return value == WeaveRunTriggerManual || value == WeaveRunTriggerPeriodic
}

// IsWeaveRunStatus 校验批次状态。
func IsWeaveRunStatus(value string) bool {
	switch value {
	case WeaveRunStatusRunning, WeaveRunStatusSuccess, WeaveRunStatusFailed:
		return true
	}
	return false
}

// TopologyWeaveRun 编织批次运行记录。计数器语义与迁移 0120 列注释一一对应：
// 产出边按信任级分级统计（verified/inferred/hypothesis），
// dropped_invalid 是幻觉噪声量化指标，conflict_yield 是向高权威边让步计数，
// already_present 是重复提议既有 ai_weave 边（不重写、原批次归属不变）。
type TopologyWeaveRun struct {
	RunID         string
	TriggerType   string
	Status        string
	ProviderID    string
	Model         string
	ResourceCount int
	BatchCount    int
	// BatchOffset 是本次周期批次在计划批次有序列表中的起始下标（0 起，按计划批次数取模）：
	// 仅在周期触发且计划批次数超过成本上限时可能非 0，窗口从该偏移环形选取，使连续周期
	// 轮转覆盖全部计划批次；手动触发与未截断轮次恒为 0（从头开始/完整覆盖）。
	BatchOffset         int
	BatchesCompleted    int
	BatchesFailed       int
	BatchesCapped       int
	TokensUsed          int
	EdgesVerified       int
	EdgesInferred       int
	EdgesHypothesis     int
	EdgesDroppedInvalid int
	EdgesConflictYield  int
	EdgesAlreadyPresent int
	Message             string
	TriggeredBy         string
	StartedAt           time.Time
	FinishedAt          *time.Time
	// RolledBackAt/RolledBackBy 回滚审计标记（migration 0121，W5）：
	// 非空表示该批次产出的全部编织边已被回滚删除。
	RolledBackAt *time.Time
	RolledBackBy string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// WeaveRunFilter 批次列表分页过滤。
type WeaveRunFilter struct {
	Status string
	Limit  int
	Offset int
}

// TopologyWeaveRunRepository 编织批次持久化接口。
type TopologyWeaveRunRepository interface {
	Create(ctx context.Context, run *TopologyWeaveRun) error
	Update(ctx context.Context, run *TopologyWeaveRun) error
	GetByID(ctx context.Context, runID string) (*TopologyWeaveRun, error)
	List(ctx context.Context, filter WeaveRunFilter) ([]TopologyWeaveRun, int64, error)
	// LatestFinishedByTrigger 返回指定触发渠道最近一个已结束（success/failed）批次，
	// 排除 excludeRunID（当前运行批次）；无历史返回 ErrNotFound。周期批次窗口轮转据此推进偏移。
	LatestFinishedByTrigger(ctx context.Context, triggerType, excludeRunID string) (*TopologyWeaveRun, error)
	// MarkRolledBack 批次回滚留痕（W5）；与 Update 分离——计数器更新不得触碰回滚列。
	MarkRolledBack(ctx context.Context, runID, userID string, at time.Time) error
}
