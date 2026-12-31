// Package domain 定义 Asset 资产管理领域模型与仓储接口（Alert §9.1 标签匹配）。
package domain

import "time"

// Application 是平台注册的应用/服务，供 Alert 接入时匹配 application_id。
type Application struct {
	ID          string // 业务 ID（UUID）
	Name        string // 应用名，如 payment-service
	Environment string // 环境 prod/staging/dev
	Namespace   string // 默认 K8s namespace（可选）
	// BusinessLine/Cluster 是全局维度锚点字段（adr-global-context-switcher 决策 1）：
	// 人工维护的自由文本，顶栏切换器与跨模块筛选的唯一权威来源；空字符串表示未登记。
	BusinessLine string
	Cluster      string
	Description  string
	// ObservabilityServiceNames 是该应用在 SigNoz/LTS 等观测后端的显式 service.name 别名。
	// 应用名与 OTel 服务名不一致时由运维在 CMDB 中维护，AI 证据链不得臆造映射。
	// 该层为已验证别名：手工维护（人工作证）或登记时第二证据 corroborate。
	ObservabilityServiceNames []string
	// UnverifiedServiceNames 是身份登记写入但尚无独立证据 corroborate 的别名层。
	// 日志/证据采集不得使用该层；验证通过后提升进 ObservabilityServiceNames。
	UnverifiedServiceNames []string
	// Origin 记录应用来源：manual/cloud_sync/identity_registration。
	Origin    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

const (
	ResourceSourceManual               = "manual"
	ResourceSourceCloudSync            = "cloud_sync"
	ResourceSourceIdentityRegistration = "identity_registration"
	// ResourceSourceCCEObservation 是 CCE 只读观测自动登记的工作负载服务资源（步骤 12.2）。
	ResourceSourceCCEObservation = "cce_observation"

	ApplicationOriginManual               = "manual"
	ApplicationOriginCloudSync            = "cloud_sync"
	ApplicationOriginIdentityRegistration = "identity_registration"

	VerificationSourceSignozServiceName = "signoz_service_name"
	VerificationSourceCMDBCloudResource = "cmdb_cloud_resource"
	VerificationSourceCCEKubeAPI        = "cce_kube_api"
	VerificationSourceManual            = "manual"

	SyncStatusActive = "active"
	SyncStatusStale  = "stale"
)

// Resource 是平台注册的资源实例，供 Alert 接入时匹配 resource_id。
type Resource struct {
	ID                   string            // 业务 ID（UUID）
	ApplicationID        string            // 所属应用 ID
	Name                 string            // 资源显示名
	ResourceType         string            // host/pod/service 等
	Namespace            string            // K8s namespace
	Pod                  string            // pod 名
	Node                 string            // node 名
	Instance             string            // Prometheus instance 等
	Source               string            // manual / cloud_sync
	IntegrationAccountID string            // 云同步来源账号
	CloudResourceID      string            // 云厂商稳定 ID
	CloudResourceType    string            // ecs/cce/rds/elb
	Region               string            // 区域
	SyncStatus           string            // active/stale（仅 cloud_sync）
	LastSyncedAt         *time.Time        // 最近同步时间
	SyncBatchID          string            // 最近成功批次
	Labels               map[string]string // 云同步标签（CES namespace/dim_name + 原生 API 增强 private_ip/flavor/vpc_id/az），每次同步整体覆盖
	// PrivateIP 私网 IP 一等字段（批次 W9c，adr 决策 4）：持久化边界从 labels.private_ip 提取写入，
	// 索引支撑采集内存阶段 IP 精确关联高频查询；labels 中的原始值保留（列是权威查询入口）。
	PrivateIP            string
	// Verified 表示资源身份声明已被独立证据或人工/云 API corroborate。
	// 身份登记产物（source=identity_registration）登记时无第二证据则为 false。
	Verified           bool
	VerificationSource string // 验证证据来源：signoz_service_name/cmdb_cloud_resource/manual 等
	VerifiedAt         *time.Time
	// TrustLevel 资源身份声明的可信度 T0-T4；空值按 Source+Verified 推导默认级别。
	TrustLevel string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}
