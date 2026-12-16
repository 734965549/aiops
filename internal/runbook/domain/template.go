package domain

import "time"

// Template 预案模板。
type Template struct {
	ID                string
	Name              string
	Description       string
	Enabled           bool
	OperationType     OperationType
	RiskLevel         RiskLevel
	MatchAlertName    string
	MatchResourceType string
	MatchEnvironment  string
	ParameterSchema   map[string]any
	RollbackPlan      map[string]any
	// MaxParallel 任务级并发度上限（批次 L5f）：同相位 running 步骤数不得超过；0=不限（历史行为）。
	// 创建执行任务时快照进任务，模板后续修改不影响在途任务。
	MaxParallel int
	CreatedBy   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Step 预案步骤模板。
type Step struct {
	ID                string
	TemplateID        string
	StepOrder         int
	Name              string
	ActionType        ActionType
	RiskLevel         RiskLevel
	DryRunSupported   bool
	DefaultDryRun     bool
	ParameterSchema   map[string]any
	DefaultParameters map[string]any
	RollbackPlan      map[string]any
	TimeoutSeconds    int
	// CommandSpecID 引用受控命令规格（exec_command_spec）；空 = 该步骤不可 Agent 展开。
	CommandSpecID string
	// MediumSelector Agent 展开时的介体选择条件；零值表示不指定（创建时须显式给 medium_id）。
	MediumSelector MediumSelector
	// DependsOn 模板级依赖声明（批次 13 跨介体 DAG）——元素为同模板内步骤 step_order。
	// 序引用而非 step_id：步骤 ID 服务端生成，作者编写时不可知，step_order 是作者心智键。
	// 展开时按序重映射为物化步骤 ID。模板内无任何声明时按 step_order 合成线性链
	// （legacy 桥）；有声明时未声明步骤为根。
	DependsOn []int
	// ContinueOnFail 失败容忍声明（批次 L5d）：该步骤失败不阻断下游、不触发 fail-fast、不使任务判失败。
	ContinueOnFail bool
	// Condition 闭集声明式条件表达式（批次 L5e，pkg/stepcond 语法）；空=无条件执行。
	// 只影响调度（false/求值出错→步骤 skipped），永不进入命令构造；只可引用本步骤的传递依赖祖先。
	Condition map[string]any
	CreatedAt time.Time
	UpdatedAt time.Time
}

// MediumSelector 介体选择条件，见 ops/runbook-contract.md §6.3。
type MediumSelector struct {
	MediumType   string   `json:"medium_type,omitempty"`
	Environment  string   `json:"environment,omitempty"`
	Region       string   `json:"region,omitempty"`
	NetworkZone  string   `json:"network_zone,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// IsZero 表示未指定任何选择条件。
func (s MediumSelector) IsZero() bool {
	return s.MediumType == "" && s.Environment == "" && s.Region == "" && s.NetworkZone == "" && len(s.Capabilities) == 0
}

// TemplateWithSteps 模板含步骤。
type TemplateWithSteps struct {
	Template Template
	Steps    []Step
}
