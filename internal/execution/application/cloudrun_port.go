package application

import "context"

// cloudrun_port.go 批次 9：cloud_run_command 平台直连执行的应用层端口。
// 实现位于 internal/execution/infrastructure/cloudrun（华为云 COC）。
// 执行语义见 ops/execution-agent-contract.md：worker 提交脚本→轮询工单→回写步骤结果。

// HuaweiCloudCredential 华为云 AK/SK 凭据，仅在 application/infrastructure 内部流转，
// 禁止写入日志、响应、审计明文或步骤 output。
type HuaweiCloudCredential struct {
	AccessKey string
	SecretKey string
	ProjectID string
}

// CloudRun 工单/实例状态字面值与华为 COC 对齐。
const (
	CloudRunStatusReady      = "READY"
	CloudRunStatusProcessing = "PROCESSING"
	CloudRunStatusAbnormal   = "ABNORMAL"
	CloudRunStatusPaused     = "PAUSED"
	CloudRunStatusCanceled   = "CANCELED"
	CloudRunStatusFinished   = "FINISHED"
)

// CloudRunScriptOrder 工单级状态快照。
type CloudRunScriptOrder struct {
	Status       string
	ExecuteCosts int64
}

// CloudRunInstanceResult 单实例执行结果；Message 为实例执行日志（华为侧总量上限 1MB）。
// COC 实例级模型无退出码字段，Status=FINISHED 即成功语义。
type CloudRunInstanceResult struct {
	Status       string
	Message      string
	ExecuteCosts int64
}

// CloudRunClient 华为 COC 低层客户端端口。
// v1 单实例语义：ExecuteScript 单批单实例，GetInstanceResult 固定查批次 1。
type CloudRunClient interface {
	// EnsureScript 按名称幂等确保脚本存在：先按精确名称查找复用，缺失则创建。
	// name 需满足 COC 约束（≤64 字符，中文/字母/数字/下划线），由调用方保证 deterministic。
	EnsureScript(ctx context.Context, cred HuaweiCloudCredential, region, name, content, riskLevel string) (scriptUUID string, err error)
	// ExecuteScript 对单个 ECS 实例发起脚本执行，返回 execute_uuid。
	// instanceID 为 ECS 实例 ID；timeoutSec 取值 5<timeout<1800（COC 约束）。
	ExecuteScript(ctx context.Context, cred HuaweiCloudCredential, region, scriptUUID, instanceID string, timeoutSec int) (executeUUID string, err error)
	// GetScriptOrder 查询工单级状态。
	GetScriptOrder(ctx context.Context, cred HuaweiCloudCredential, region, executeUUID string) (CloudRunScriptOrder, error)
	// GetInstanceResult 查询批次 1 内单实例执行结果（状态+执行日志）。
	GetInstanceResult(ctx context.Context, cred HuaweiCloudCredential, region, executeUUID string) (CloudRunInstanceResult, error)
}

// CloudCredentialResolver 按 integration 账号 ID 解析华为云 AK/SK。
// 实现走 integration_credential_ref + Vault 解密链，与 observability 华为凭据链同语义。
type CloudCredentialResolver interface {
	ResolveHuaweiCloud(ctx context.Context, accountID string) (HuaweiCloudCredential, error)
}
