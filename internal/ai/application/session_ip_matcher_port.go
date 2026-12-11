package application

import "context"

// SessionResourceIPMatcher 由 asset 上下文实现并注入 PostgreSQL 证据采集器
//（adr-cmdb-trust-provenance 决策 4）：采集器内存阶段用完整客户端 IP 精确匹配
// 同账号云同步资源。实现方负责对象级数据范围校验。
// 硬约束：完整 IP 只存在于此调用的内存生命周期，不得进入证据 payload、Prompt、日志或审计。
type SessionResourceIPMatcher interface {
	MatchResourceByPrivateIP(ctx context.Context, userID string, q SessionResourceIPMatchQuery) (*SessionResourceIPMatch, error)
}

// SessionResourceIPMatchQuery 匹配请求：账号/区域限定 + 完整私网 IP（内存态）。
type SessionResourceIPMatchQuery struct {
	AccountID string
	Region    string
	PrivateIP string
}

// SessionResourceIPMatch 唯一命中结果；命中多条（共享 IP/代理）时 Ambiguous=true，
// 采集器必须放弃归属而不是猜测。
type SessionResourceIPMatch struct {
	ResourceID   string
	ResourceName string
	// CloudResourceID/CloudResourceType 是命中资源的云厂商 ID 与类型（如 ecs），用于判断该 IP 是否属于 CCE 节点（P1-1）。
	CloudResourceID   string
	CloudResourceType string
	Ambiguous         bool
}

// NetworkDependencyRecorder 由 asset 上下文实现；采集证据落库后上报 IP 精确匹配观测，
// 由资产侧创建/更新携带 client_ip_exact_match（T3）源类型的依赖候选（adr 决策 4/6）。
type NetworkDependencyRecorder interface {
	RecordObservedNetworkDependency(ctx context.Context, input ObservedNetworkDependencyInput) error
}

// ObservedNetworkDependencyInput 上报输入：只含资源业务 ID 与证据坐标，绝不含完整 IP。
type ObservedNetworkDependencyInput struct {
	SourceResourceID      string
	TargetCloudResourceID string
	AccountID             string
	Region                string
	EvidenceID            string
	ObservedAt            int64
	SessionCount          int
}
