package domain

import "time"

// Task 执行任务主记录。
type Task struct {
	ID                string
	Name              string
	SourceType        SourceType
	SourceID          string
	OperationType     OperationType
	TargetType        string
	TargetID          string
	TargetName        string
	Environment       string
	RiskLevel         RiskLevel
	Status            TaskStatus
	ExecutionMode     ExecutionMode
	MediumID          string
	AgentID           string
	DispatchStatus    DispatchStatus
	LeaseID           string
	CommandSpecID     string
	Parameters        map[string]any
	RollbackPlan      map[string]any
	RunbookTemplateID string
	RunbookSnapshot   map[string]any
	DryRun            bool
	ResultSummary     string
	ErrorMessage      string
	// ApprovalID 批次 L5c：high/critical 创建时自动提交的审批单业务 ID（object_type=execution）；
	// 无审批任务为空串。listener 回推按此匹配防陈旧事件误推。
	ApprovalID string
	// MaxParallel 批次 L5f：任务级并发度上限（同相位 running 步骤数不得超过）；0=不限（历史行为）。
	// 创建时由 Runbook 模板快照，运行期不可变。
	MaxParallel int
	CreatedBy   string
	ConfirmedBy string
	ExecutedBy  string
	ConfirmedAt *time.Time
	StartedAt   *time.Time
	FinishedAt  *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Step 执行步骤。
type Step struct {
	ID              string
	TaskID          string
	StepOrder       int
	Name            string
	ActionType      string
	Status          StepStatus
	Phase           StepPhase
	RunbookStepID   string
	CommandSpecID   string
	CommandTemplate string
	Arguments       map[string]any
	// MediumID 步骤级介体绑定（批次 13 跨介体 DAG）——步骤执行模式按此介体实时派生。
	// 迁移 0096 前的历史行由回填继承任务介质；新物化行恒非空。
	MediumID string
	// DependsOn 物化依赖快照（同任务内步骤 step_id 列表）——空=根节点。
	// legacy 顺序任务在展开时合成线性链后物化，消费侧不区分来源。
	DependsOn []string
	// ContinueOnFail 批次 L5d：模板声明的失败容忍标志——该步骤 failed 不阻断下游、
	// 不触发 fail-fast 门、不使任务判 failed（失败仍如实呈现在步骤状态与任务摘要中）。
	ContinueOnFail bool
	// Attempt 批次 L5d：执行轮次（从 1 起；手动重试每次 +1）。0 视同 1（历史行）。
	// 日志条目携带所属轮次，原轮次日志保留。
	Attempt int
	// Condition 批次 L5e：闭集声明式条件表达式（pkg/stepcond 语法）；空=无条件执行。
	// 只影响调度（false/求值出错→步骤 skipped），永不进入命令构造。
	Condition       map[string]any
	OutputRedaction map[string]any
	WorkingDir      string
	RequiresTTY     bool
	Parameters      map[string]any
	RiskLevel       RiskLevel
	DryRun          bool
	DryRunSupported bool
	RollbackPlan    map[string]any
	TimeoutSeconds  int
	Output          map[string]any
	ErrorMessage    string
	StartedAt       *time.Time
	FinishedAt      *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}
