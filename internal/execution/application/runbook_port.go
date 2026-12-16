package application

import (
	"context"

	apperr "github.com/734965549/aiops/pkg/errors"
)

// ExecutableRunbook is the execution-side view of a Runbook.
type ExecutableRunbook struct {
	TemplateID      string
	Name            string
	Description     string
	OperationType   string
	RiskLevel       string
	RollbackPlan    map[string]any
	ParameterSchema map[string]any
	// MaxParallel 批次 L5f：模板声明的任务级并发度上限（0=不限），创建时快照进任务。
	MaxParallel int
	Steps       []ExecutableRunbookStep
}

// ExecutableRunbookStep is the execution-side view of a Runbook step.
type ExecutableRunbookStep struct {
	StepID            string
	StepOrder         int
	Name              string
	ActionType        string
	RiskLevel         string
	DryRunSupported   bool
	DefaultDryRun     bool
	ParameterSchema   map[string]any
	DefaultParameters map[string]any
	RollbackPlan      map[string]any
	TimeoutSeconds    int
	CommandSpecID     string
	MediumSelector    RunbookMediumSelector
	// DependsOn 模板级依赖声明（批次 13）——同模板步骤 step_order 序引用，
	// 展开时重映射为物化步骤 ID。空切片：DAG 模板中为根/legacy 模板中线性合成。
	DependsOn []int
	// ContinueOnFail 批次 L5d：失败容忍声明；展开时物化进 exec_step。
	ContinueOnFail bool
	// Condition 批次 L5e：闭集声明式条件表达式（pkg/stepcond 语法）；展开时物化并复核。
	Condition map[string]any
}

// RunbookMediumSelector is the execution-side view of a step medium selector.
type RunbookMediumSelector struct {
	MediumType   string
	Environment  string
	Region       string
	NetworkZone  string
	Capabilities []string
}

// RunbookLoader loads the execution view required to create a task.
type RunbookLoader interface {
	GetForExecution(ctx context.Context, templateID string) (*ExecutableRunbook, error)
}

// NoopRunbookLoader is used when Runbook is not wired.
type NoopRunbookLoader struct{}

func (NoopRunbookLoader) GetForExecution(context.Context, string) (*ExecutableRunbook, error) {
	return nil, apperr.New(apperr.CodeUnavailable, "runbook loader is not configured")
}
