package domain

import "time"

// MetricQuery 指标查询条件，见 ops/cloud-observability-contract.md §5.1。
type MetricQuery struct {
	AccountID string
	Provider  string
	Region    string
	// ProjectID 可选；多项目账号显式指定，缺省时由 provider 按账号/region 配置解析。
	ProjectID       string
	Namespace       string
	Metric          string
	Dimensions      map[string]string
	From            int64
	To              int64
	Period          int
	Aggregator      string
	ResourceID      string `json:"-"`
	CloudResourceID string `json:"-"`
	// SnapshotRequired 标记 AI 路径必须在定稿后补存 payload；初始记录保持 collecting，不能支撑结论。
	SnapshotRequired bool      `json:"-"`
	CollectedAt      time.Time `json:"-"`
	// AllowLongWindow 仅供 AI 只读工具路径使用：允许 >7 天最长 30 天窗口，
	// 但 period 不得小于 3600（小时级），避免超过 1440 点上限。
	// 不参与 HTTP 绑定与 evidence 哈希，普通查询仍保持 7 天上限。
	AllowLongWindow bool `json:"-"`
}

// LogQuery 日志搜索条件，见 ops/cloud-observability-contract.md §5.2。
type LogQuery struct {
	AccountID  string
	Provider   string
	Service    string
	ResourceID string
	Keyword    string
	TraceID    string
	From       int64
	To         int64
	Limit      int
	// MinSeverity 是仅供 AI 只读证据采集使用的最低日志级别（TRACE/DEBUG/INFO/WARN/ERROR/FATAL），
	// 不由公共 HTTP 搜索接口绑定；支持服务端过滤的后端（signoz）下推，其余由调用方本地过滤。
	// 为空时不序列化，保持既有查询哈希不变。
	MinSeverity string `json:",omitempty"`
	// ResourceAttributes 是仅供 AI 只读证据采集使用的资源属性等值过滤（证据完备性 P1-4），
	// 不由公共 HTTP 搜索接口绑定；用于按 k8sattributes 属性（k8s.namespace.name 等）做工作负载锚定检索。
	// 键值由调用方（采集编排）构造，不支持后端时可能报错或失效，调用方按显式失败/空结果如实处理。
	ResourceAttributes map[string]string `json:",omitempty"`
}

// TraceQuery 链路查询条件，见 ops/cloud-observability-contract.md §5.3。
type TraceQuery struct {
	AccountID    string
	Provider     string
	Service      string
	Operation    string
	TraceID      string
	ErrorOnly    bool
	MinLatencyMS int
	From         int64
	To           int64
	Limit        int
	// IncludeSpanAttributes 要求返回依赖证据属性（批次 X5a）：
	// db.system/server.address/db.name/server.port。服务两条链路——后台依赖扫描
	// 与诊断时定点查询（证据完备性 P1-4b）；常规 trace 浏览不需要属性载荷；
	// 华为 APM 不支持时静默留空（契约登记）。
	IncludeSpanAttributes bool
	// ResourceAttributes 是仅供 AI 只读证据采集使用的资源属性等值过滤（证据完备性 P1-4），
	// 不由公共 HTTP 查询接口绑定；用于按 k8sattributes 属性做工作负载锚定的 db span 检索。
	ResourceAttributes map[string]string `json:",omitempty"`
}

// TopologyQuery 拓扑查询条件，见 ops/cloud-observability-contract.md §5.4。
type TopologyQuery struct {
	AccountID     string
	Provider      string
	ApplicationID string
	From          int64
	To            int64
}

// AssetDiscoveryQuery 云资源发现查询（Provider Port，供 Asset Sync 与 Agent 工具复用）。
type AssetDiscoveryQuery struct {
	AccountID    string
	Provider     string
	Region       string
	ResourceType string
	Keyword      string
	Limit        int
}

// AlertRuleQuery 告警规则查询（Provider Port，供巡检与 Agent 工具复用）。
type AlertRuleQuery struct {
	AccountID string
	Provider  string
	Region    string
	Namespace string
	Keyword   string
	Limit     int
}
