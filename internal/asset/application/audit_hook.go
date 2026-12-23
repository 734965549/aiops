package application

import "context"

// AuditAction 资产审计动作。
type AuditAction string

const (
	AuditCreateApplication      AuditAction = "create"
	AuditUpdateApplication      AuditAction = "update"
	AuditDeleteApplication      AuditAction = "delete"
	AuditCreateResource         AuditAction = "create"
	AuditUpdateResource         AuditAction = "update"
	AuditDeleteResource         AuditAction = "delete"
	AuditCreateResourceRelation AuditAction = "create"
	AuditDeleteResourceRelation AuditAction = "delete"
	AuditCreateMatchRule        AuditAction = "create"
	AuditUpdateMatchRule        AuditAction = "update"
	AuditDeleteMatchRule        AuditAction = "delete"
	// 同步批次生命周期独立 action（ops/cloud-observability-contract.md §5.5）；统一 action=sync 已停用，仅存在于历史审计行：
	// sync_started 在 TriggerSync 创建 running 批次后即时写入；sync_finished 在批次落终态后写入，
	// payload 含嵌套 summary/scopes；sync_reaped 在崩溃批次被回收时写入，actor 取原批次 triggered_by。
	AuditAssetSyncStarted                  AuditAction = "sync_started"
	AuditAssetSyncFinished                 AuditAction = "sync_finished"
	AuditAssetSyncReaped                   AuditAction = "sync_reaped"
	AuditProposeDependencyCandidate        AuditAction = "propose"
	AuditConfirmDependencyCandidate        AuditAction = "confirm"
	AuditRejectDependencyCandidate         AuditAction = "reject"
	AuditProposeServiceIdentity            AuditAction = "propose"
	AuditRegisterServiceIdentity           AuditAction = "register"
	AuditIgnoreServiceIdentity             AuditAction = "ignore"
	AuditEvaluateServiceIdentityAutomation AuditAction = "auto_evaluate"
	AuditAutoRegisterServiceIdentity       AuditAction = "auto_register"
	AuditRollbackServiceIdentityAutomation AuditAction = "rollback"
	AuditPromoteServiceIdentity            AuditAction = "promote"
	AuditConfirmDBAccountAttribution       AuditAction = "confirm"
	AuditRejectDBAccountAttribution        AuditAction = "reject"
	AuditRegisterDBAccountAttribution      AuditAction = "register"
	AuditRegisterDBDirectCredential        AuditAction = "register"
	AuditUpdateDBDirectCredential          AuditAction = "update"
	AuditDeleteDBDirectCredential          AuditAction = "delete"
	AuditTestDBDirectCredential            AuditAction = "test_connection"
	// 编织批次汇总审计（adr-huawei-native-first-sync W3）：批次级一条，不逐边写防洪泛；
	// 边的溯源由 asset_resource_relation.ai_run_id 承载。
	AuditWeaveTopologyRun AuditAction = "weave_run"
	// 运行时织网开关更新审计（2026-12-22）：前端关闭/开启周期织网或生命周期重验时写一条。
	AuditUpdateWeaveSettings AuditAction = "update_settings"
)

// AuditRecord 审计载荷。
type AuditRecord struct {
	ResourceType string
	ResourceID   string
	Action       AuditAction
	UserID       string
	Payload      map[string]any
}

// AuditRecorder 审计写入接口。
type AuditRecorder interface {
	Record(ctx context.Context, rec AuditRecord) error
}

// NoopAuditRecorder 空实现。
type NoopAuditRecorder struct{}

func (NoopAuditRecorder) Record(context.Context, AuditRecord) error { return nil }
