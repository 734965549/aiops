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
	CreatedBy         string
	CreatedAt         time.Time
	UpdatedAt         time.Time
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
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// MediumSelector 介体选择条件，见 ops/runbook-contract.md §6.3。
type MediumSelector struct {
	MediumType   string   `json:"medium_type,omitempty"`
	Environment  string   `json:"environment,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// IsZero 表示未指定任何选择条件。
func (s MediumSelector) IsZero() bool {
	return s.MediumType == "" && s.Environment == "" && len(s.Capabilities) == 0
}

// TemplateWithSteps 模板含步骤。
type TemplateWithSteps struct {
	Template Template
	Steps    []Step
}
