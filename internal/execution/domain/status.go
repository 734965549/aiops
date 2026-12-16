package domain

// TaskStatus 执行任务状态（ops/execution-contract.md §4.1）。
type TaskStatus string

const (
	// StatusPendingApproval 批次 L5c：high/critical 风险任务创建后等待审批——
	// 全封闭状态（不可确认/执行/拒绝/调度），只能由审批终态或审批撤回驱动（§3.1.2）。
	StatusPendingApproval TaskStatus = "pending_approval"
	StatusPendingConfirm  TaskStatus = "pending_confirm"
	StatusPendingExecute  TaskStatus = "pending_execute"
	StatusRunning         TaskStatus = "running"
	StatusSuccess         TaskStatus = "success"
	StatusFailed          TaskStatus = "failed"
	StatusCancelled       TaskStatus = "cancelled"
	// 回滚链路（批次 8）：failed 任务手动发起回滚后经 CONFIRM 确认执行，
	// rolled_back/rollback_failed 均为终态（rollback_failed 需人工介入）。
	StatusRollbackPending TaskStatus = "rollback_pending"
	StatusRollbackRunning TaskStatus = "rollback_running"
	StatusRolledBack      TaskStatus = "rolled_back"
	StatusRollbackFailed  TaskStatus = "rollback_failed"
)

var allTaskStatuses = []TaskStatus{
	StatusPendingApproval, StatusPendingConfirm, StatusPendingExecute, StatusRunning,
	StatusSuccess, StatusFailed, StatusCancelled,
	StatusRollbackPending, StatusRollbackRunning, StatusRolledBack, StatusRollbackFailed,
}

func (s TaskStatus) IsValid() bool {
	for _, v := range allTaskStatuses {
		if s == v {
			return true
		}
	}
	return false
}

func (s TaskStatus) IsTerminal() bool {
	return s == StatusSuccess || s == StatusFailed || s == StatusCancelled ||
		s == StatusRolledBack || s == StatusRollbackFailed
}

// StepStatus 步骤状态。
type StepStatus string

const (
	StepPending StepStatus = "pending"
	StepRunning StepStatus = "running"
	StepSuccess StepStatus = "success"
	StepFailed  StepStatus = "failed"
	// StepSkipped 批次 L5e：条件表达式求值为 false/出错（或级联）而未执行的步骤——
	// 终态；作为依赖计为"已满足"（排序约束语义，ops/execution-contract.md §3.6）。
	StepSkipped StepStatus = "skipped"
)

func (s StepStatus) IsValid() bool {
	switch s {
	case StepPending, StepRunning, StepSuccess, StepFailed, StepSkipped:
		return true
	default:
		return false
	}
}

// StepPhase 步骤相位（批次 8）：forward 为正向执行步骤，rollback 为回滚步骤。
// 回滚步骤在发起回滚时逆序物化追加进同一任务；租赁按任务状态感知相位，
// fail-fast 遗留的 forward pending 步骤在回滚相位天然不可调度。
type StepPhase string

const (
	StepPhaseForward  StepPhase = "forward"
	StepPhaseRollback StepPhase = "rollback"
)

func (p StepPhase) IsValid() bool {
	return p == StepPhaseForward || p == StepPhaseRollback
}
