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
	CreatedBy         string
	ConfirmedBy       string
	ExecutedBy        string
	ConfirmedAt       *time.Time
	StartedAt         *time.Time
	FinishedAt        *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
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
	DependsOn       []string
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
