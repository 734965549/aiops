package application

import (
	"context"
	"strings"
)

// 批次 L5h：Agent Loop 的 Runbook 目录读取（runbooks.list，只读）与执行计划提议
// （execution.tasks.propose，唯一的写入口）。契约 ops/ai-contract.md §10.12.3。
//
// 安全姿态（用户决策开放 propose，边界不变）：
//   - 模型只能"提议"——任务由 Execution TaskService 以当前用户身份创建，来源 ai_conversation，
//     初始状态恒为 pending_confirm（high/critical 为 pending_approval），真实执行仍须人输入 CONFIRM；
//   - 仅允许 Runbook 模板 + agent 执行族：不接收风险等级/环境/执行模式/来源等任何可影响风险与准入的参数
//     （参数 Schema 闭集，未知键一律拒绝），风险由平台按模板/规格/介体/环境派生；
//   - execution.tasks.dispatch / execution.command.run 永远不可达（权限 deny，且不在任何注册表）。

const (
	chatToolRunbooksList = "runbooks.list"

	chatPermissionRunbooksRead    = "app:runbooks:read"
	chatPermissionExecutionCreate = "app:executions:create"

	chatRunbooksListDefaultLimit = 10
	chatRunbooksListMaxLimit     = 20
	chatRunbooksKeywordMaxRunes  = 100

	// chatProposeMaxPerTurn 单次对话回合内最多成功提议的任务数。
	chatProposeMaxPerTurn = 2

	chatProposeMaxReasonRunes = 500
	chatProposeMaxNameRunes   = 100
	chatProposeMaxIDRunes     = 128
	chatProposeMaxSteps       = 20
	chatProposeMaxStepKeys    = 20
	chatProposeMaxParamsBytes = 8 * 1024
)

// 提议适配器共享的契约常量（跨上下文适配器与应用层同源，避免魔法值漂移）。
const (
	// ProposalMaxOpenPerSession 单会话内未终态 AI 提议任务数上限（适配器侧强制）。
	ProposalMaxOpenPerSession = 5
	// ProposalMetaKey 任务 parameters 中记录 AI 提议来源的保留键（以下划线开头，模型参数不可写入此类键）。
	ProposalMetaKey = "_ai_proposal"
	// ProposalNamePrefix AI 提议任务名前缀，确认页一眼可辨来源。
	ProposalNamePrefix = "[AI 建议] "
)

// RunbookCatalogQuery runbooks.list 查询。AlertID 来自会话告警上下文（模型不可指定）。
type RunbookCatalogQuery struct {
	Keyword string
	AlertID string
	Limit   int
}

// RunbookMediumRequirement 单步介体要求摘要（2026-12-17 补充）。
// 模型提议前据此判断环境内是否存在兼容介体，避免空耗 invalid_argument 轮次；
// 字段与 Runbook 模板 medium_selector 同语义，空 selector（无要求）时整体缺省。
type RunbookMediumRequirement struct {
	MediumType   string   `json:"medium_type,omitempty"`
	Environment  string   `json:"environment,omitempty"`
	Region       string   `json:"region,omitempty"`
	NetworkZone  string   `json:"network_zone,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// RunbookCandidateStep 候选模板的单步摘要；ParameterSchema 经体积压缩，
// DefaultParameterKeys 只给键名不给值（默认参数值不进入模型输入）。
type RunbookCandidateStep struct {
	StepID               string                    `json:"step_id"`
	Order                int                       `json:"order"`
	Name                 string                    `json:"name"`
	RiskLevel            string                    `json:"risk_level"`
	DependsOn            []int                     `json:"depends_on,omitempty"`
	ContinueOnFail       bool                      `json:"continue_on_fail,omitempty"`
	HasCondition         bool                      `json:"has_condition,omitempty"`
	DryRunSupported      bool                      `json:"dry_run_supported,omitempty"`
	ParameterSchema      map[string]any            `json:"parameter_schema,omitempty"`
	DefaultParameterKeys []string                  `json:"default_parameter_keys,omitempty"`
	MediumRequirement    *RunbookMediumRequirement `json:"medium_requirement,omitempty"`
}

// RunbookCandidate 可被提议的 Runbook 模板（仅 enabled 且全部步骤可展开为 Agent 执行）。
type RunbookCandidate struct {
	TemplateID     string                 `json:"template_id"`
	Name           string                 `json:"name"`
	Description    string                 `json:"description,omitempty"`
	RiskLevel      string                 `json:"risk_level"`
	Recommended    bool                   `json:"recommended,omitempty"`
	MatchedReason  string                 `json:"matched_reason,omitempty"`
	MaxParallel    int                    `json:"max_parallel,omitempty"`
	Steps          []RunbookCandidateStep `json:"steps"`
	StepsTruncated bool                   `json:"steps_truncated,omitempty"`
}

// RunbookCatalogResult runbooks.list 结果。
type RunbookCatalogResult struct {
	Status    string
	Reason    string
	Templates []RunbookCandidate
	// ExcludedNotAgentReady 因步骤无法展开为 Agent 执行而被排除的启用模板数（如实披露，不静默过滤）。
	ExcludedNotAgentReady int
	Truncated             bool
}

// RunbookCatalogPort Runbook 目录只读端口（跨上下文窄接口，适配 runbook TemplateService）。
type RunbookCatalogPort interface {
	List(ctx context.Context, userID string, q RunbookCatalogQuery) (*RunbookCatalogResult, error)
}

// ExecutionProposalInput 提议入参。Parameters 为 step_id → 参数覆盖对象；
// 只有字段本身，不含风险/环境/来源——这些由适配器/Execution 服务固定或派生。
type ExecutionProposalInput struct {
	SessionID  string
	TemplateID string
	Name       string
	Reason     string
	MediumID   string
	DryRun     bool
	Parameters map[string]map[string]any
}

// ExecutionProposalResult 提议结果。Duplicate=true 表示本会话已有同模板未终态提议，复用而非新建。
type ExecutionProposalResult struct {
	TaskID     string
	Name       string
	Status     string
	RiskLevel  string
	ApprovalID string
	Duplicate  bool
}

// ExecutionProposalPort 执行计划提议端口（适配 Execution TaskService）。
type ExecutionProposalPort interface {
	Propose(ctx context.Context, userID string, in ExecutionProposalInput) (*ExecutionProposalResult, error)
}

// ProposalRejectedError 是提议被业务规则拒绝（非系统故障）：Status 映射为观测状态，
// Reason 是可回显给模型的安全文案（不含内部错误细节）。
type ProposalRejectedError struct {
	Status string
	Reason string
}

func (e *ProposalRejectedError) Error() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Status + ": " + e.Reason)
}

// 提议拒绝状态码（观测 status 取值，模型据此如实向用户说明）。
const (
	proposalStatusRejected      = "rejected"
	proposalStatusQuotaExceeded = "quota_exceeded"
)
