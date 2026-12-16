package domain

import "strings"

// SourceType 任务来源。
type SourceType string

const (
	SourceAlert          SourceType = "alert"
	SourceManual         SourceType = "manual"
	SourceAIConversation SourceType = "ai_conversation"
	SourceInspection     SourceType = "inspection"
	// SourceChange 变更发布步骤生成的执行任务（批次 W4c 契约设计值）。
	// 批次 L5c 修复：该值自 W4c 起即被 change 适配器传入却不在枚举内——
	// Create 校验必拒且 activateStep 静默吞错，变更→执行链实质断链；
	// 本批补枚举修复断链，同时作为审批豁免判别键（§3.1.2）。
	SourceChange SourceType = "change"
)

func (s SourceType) IsValid() bool {
	switch s {
	case SourceAlert, SourceManual, SourceAIConversation, SourceInspection, SourceChange:
		return true
	default:
		return false
	}
}

// ExecutionMode 执行模式。
type ExecutionMode string

const (
	ModeSimulated ExecutionMode = "simulated"
	ModeAgent     ExecutionMode = "agent"
	ModeAdapter   ExecutionMode = "adapter"
	// ModeMixed 混合模式展示值（批次 13）：跨介体 DAG 任务的步骤分属 agent/adapter
	// 双模式时的任务级标记——调度不消费此列，执行权威在步骤介体实时派生。
	ModeMixed ExecutionMode = "mixed"
)

func (m ExecutionMode) IsValid() bool {
	switch m {
	case ModeSimulated, ModeAgent, ModeAdapter:
		return true
	default:
		return false
	}
}

// ExecutionModeForMedium 按介体类型派生执行模式（批次 9/11/12）：
// cloud_run_command 由平台 worker 直连云厂商 API（adapter，无 lease）；
// kubernetes_pod 由平台 worker 经 WebSocket exec 直连集群（adapter，同步流式）；
// database_readonly 由平台 worker 经数据库驱动只读事务直连（adapter，同步流式）；
// 其余介体类型经执行代理租赁（agent）。
func ExecutionModeForMedium(mediumType MediumType) ExecutionMode {
	if mediumType == MediumCloudRunCmd || mediumType == MediumK8sPod || mediumType == MediumDBReadonly {
		return ModeAdapter
	}
	return ModeAgent
}

// DispatchStatus 代理分发状态。
type DispatchStatus string

const (
	DispatchPending    DispatchStatus = "pending_dispatch"
	DispatchLeased     DispatchStatus = "leased"
	DispatchDispatched DispatchStatus = "dispatched"
	DispatchFailed     DispatchStatus = "dispatch_failed"
)

// OperationType 操作类型。
type OperationType string

const (
	OpRestart OperationType = "restart"
	OpScale   OperationType = "scale"
	OpScript  OperationType = "script"
	OpRunbook OperationType = "runbook"
	OpCustom  OperationType = "custom"
	OpCommand OperationType = "command"
)

func (o OperationType) IsValid() bool {
	switch o {
	case OpRestart, OpScale, OpScript, OpRunbook, OpCustom, OpCommand:
		return true
	default:
		return false
	}
}

// RiskLevel 风险等级。
type RiskLevel string

const (
	RiskLow      RiskLevel = "low"
	RiskMedium   RiskLevel = "medium"
	RiskHigh     RiskLevel = "high"
	RiskCritical RiskLevel = "critical"
)

func (r RiskLevel) IsValid() bool {
	switch r {
	case RiskLow, RiskMedium, RiskHigh, RiskCritical:
		return true
	default:
		return false
	}
}

// DefaultRiskForOperation 按操作类型与环境映射默认风险。
func DefaultRiskForOperation(op OperationType, environment string) RiskLevel {
	env := strings.ToLower(strings.TrimSpace(environment))
	isProd := env == "prod" || env == "production"
	switch op {
	case OpScript, OpRunbook:
		if isProd {
			return RiskMedium
		}
		return RiskLow
	case OpRestart, OpScale, OpCustom:
		return RiskMedium
	default:
		return RiskMedium
	}
}

// RiskRank 风险等级序（越大越高）。
func RiskRank(r RiskLevel) int {
	switch r {
	case RiskLow:
		return 1
	case RiskMedium:
		return 2
	case RiskHigh:
		return 3
	case RiskCritical:
		return 4
	default:
		return 0
	}
}

// ResolveRiskLevel 计算任务风险：默认规则 + 可选覆盖（不可低于默认）。
func ResolveRiskLevel(op OperationType, environment, override string) (RiskLevel, error) {
	base := DefaultRiskForOperation(op, environment)
	override = strings.ToLower(strings.TrimSpace(override))
	if override == "" {
		return base, nil
	}
	requested := RiskLevel(override)
	if !requested.IsValid() {
		return "", ErrInvalidArgument
	}
	if RiskRank(requested) < RiskRank(base) {
		return "", ErrInvalidArgument
	}
	return requested, nil
}

// InitialStatusForRisk 按风险决定创建后初始状态。
func InitialStatusForRisk(risk RiskLevel) TaskStatus {
	if risk == RiskLow {
		return StatusPendingExecute
	}
	return StatusPendingConfirm
}
