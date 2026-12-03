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
	Ambiguous    bool
}
