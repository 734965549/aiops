package application

import "context"

// AuditAction 执行任务审计动作。
type AuditAction string

const (
	AuditCreate            AuditAction = "create"
	AuditConfirm           AuditAction = "confirm"
	AuditReject            AuditAction = "reject"
	AuditExecute           AuditAction = "execute"
	AuditAlertCreate       AuditAction = "execution_create"
	AuditCreateFromRunbook AuditAction = "create_from_runbook"
	AuditMediumCreate      AuditAction = "create"
	AuditMediumUpdate      AuditAction = "update"
	AuditMediumDisable     AuditAction = "disable"
	AuditAgentRegister     AuditAction = "register"
	// 批次 8 回滚编排动作。
	AuditRollbackInitiate AuditAction = "rollback_initiate"
	AuditRollbackConfirm  AuditAction = "rollback_confirm"
	AuditRollbackCancel   AuditAction = "rollback_cancel"
	AuditAgentHeartbeat   AuditAction = "heartbeat"
	// 批次 10 token 强化动作。
	AuditAgentTokenRotate AuditAction = "token_rotate"
	AuditAgentTokenRevoke AuditAction = "token_revoke"
	AuditDispatch         AuditAction = "dispatch"
	AuditAgentLog         AuditAction = "agent_log"
	AuditAgentResult      AuditAction = "agent_result"
	// 批次 J3 租约续期动作。
	AuditLeaseRenewed AuditAction = "lease_renewed"
	// 批次 9 平台直连执行动作。
	AuditCloudRunDispatch AuditAction = "cloudrun_dispatch"
	AuditCloudRunResult   AuditAction = "cloudrun_result"
	// 批次 11 kubernetes_pod 平台直连执行动作。
	AuditKubeExecDispatch AuditAction = "kubeexec_dispatch"
	AuditKubeExecResult   AuditAction = "kubeexec_result"
	// 批次 12 database_readonly 平台直连执行动作。
	AuditDBExecDispatch AuditAction = "dbexec_dispatch"
	AuditDBExecResult   AuditAction = "dbexec_result"
	// 批次 L5c 高风险审批门禁动作（resource_type=execution）。
	AuditApprovalSubmitted AuditAction = "approval_submitted"
	AuditApprovalApproved  AuditAction = "approval_approved"
	AuditApprovalRejected  AuditAction = "approval_rejected"
	// 批次 L5d 失败步骤手动重试 / 批次 L5e 条件步骤跳过（resource_type=execution）。
	AuditStepRetry   AuditAction = "step_retry"
	AuditStepSkipped AuditAction = "step_skipped"
	// 批次 L5b 受控脚本库管理面动作（resource_type=execution_command_spec）。
	AuditCommandSpecCreate  AuditAction = "create"
	AuditCommandSpecUpdate  AuditAction = "update"
	AuditCommandSpecEnable  AuditAction = "enable"
	AuditCommandSpecDisable AuditAction = "disable"
)

// AuditRecord 审计载荷。
type AuditRecord struct {
	ResourceType string
	ResourceID   string
	Action       AuditAction
	UserID       string
	Payload      map[string]any
}

// AuditRecorder 审计接口。
type AuditRecorder interface {
	Record(ctx context.Context, rec AuditRecord) error
}

// NoopAuditRecorder 空实现。
type NoopAuditRecorder struct{}

func (NoopAuditRecorder) Record(context.Context, AuditRecord) error { return nil }
