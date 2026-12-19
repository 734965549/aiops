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
	RunID               string
	TriggerType         string
	Status              string
	ProviderID          string
	Model               string
	ResourceCount       int
	BatchCount          int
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
	// MarkRolledBack 批次回滚留痕（W5）；与 Update 分离——计数器更新不得触碰回滚列。
	MarkRolledBack(ctx context.Context, runID, userID string, at time.Time) error
}
