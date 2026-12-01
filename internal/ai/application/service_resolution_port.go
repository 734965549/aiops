package application

import "context"

// ApplicationLogServiceResolveQuery 用云资源坐标请求 CMDB 依赖+别名解析。
type ApplicationLogServiceResolveQuery struct {
	CloudResourceID   string
	AccountID         string
	Region            string
	CloudResourceType string
}

// ApplicationLogServiceResolution 是 AI 侧脱敏后的服务候选解析结果。
type ApplicationLogServiceResolution struct {
	ServiceCandidates []string
	CandidateSources  map[string]string
	Limitations       []string
}

// ApplicationLogServiceResolver 由 asset 上下文实现并注入 PostgreSQL 证据采集器。
// 实现方负责对象级数据范围校验；解析失败不得让 AI 绕过授权或猜测服务名。
type ApplicationLogServiceResolver interface {
	ResolveServiceCandidates(ctx context.Context, userID string, q ApplicationLogServiceResolveQuery) (*ApplicationLogServiceResolution, error)
}
