package domain

import (
	"encoding/json"
	"strings"
	"time"
)

// MetricPoint 指标采样点。
type MetricPoint struct {
	TS    int64   `json:"ts"`
	Value float64 `json:"value"`
}

// MetricSeries 指标时间序列。
type MetricSeries struct {
	Metric string            `json:"metric"`
	Unit   string            `json:"unit"`
	Labels map[string]string `json:"labels"`
	Points []MetricPoint     `json:"points"`
	// QueryProjectID / QueryPeriod / QueryAggregator 记录 provider 实际生效的查询口径。
	QueryProjectID  string `json:"-"`
	QueryPeriod     int    `json:"-"`
	QueryAggregator string `json:"-"`
}

// LogEntry 脱敏日志摘要。
type LogEntry struct {
	Timestamp int64             `json:"timestamp"`
	Level     string            `json:"level"`
	Service   string            `json:"service"`
	Message   string            `json:"message"`
	TraceID   string            `json:"trace_id,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
	Ref       string            `json:"ref,omitempty"`
}

// TraceSpan 链路 Span 摘要。
type TraceSpan struct {
	TraceID      string `json:"trace_id"`
	SpanID       string `json:"span_id"`
	ParentSpanID string `json:"parent_span_id,omitempty"`
	Service      string `json:"service"`
	Operation    string `json:"operation"`
	StartTime    int64  `json:"start_time"`
	DurationMS   int    `json:"duration_ms"`
	Status       string `json:"status"`
	Error        bool   `json:"error"`
	ErrorSummary string `json:"error_summary,omitempty"`
	// Attributes 查询选中的 span 属性（批次 X5a：db.system/server.address/db.name/server.port）。
	// 安全边界：server.address 的 IP 不得进入日志/Prompt/审计明文（adr 决策 4 同口径），
	// 消费方只做命中解析不原样外发。华为 APM 不支持属性级查询，该字段恒空（契约登记）。
	Attributes map[string]string `json:"attributes,omitempty"`
}

// Trace 依赖证据扫描关注的属性键（批次 X5，adr-cmdb-trust-provenance 步骤 6；
// 步骤 14.2 补充旧字段与 k8s 资源属性回退，按 203 SigNoz 实测数据校准）。
const (
	TraceAttrDBSystem   = "db.system"
	TraceAttrServerAddr = "server.address"
	TraceAttrDBName     = "db.name"
	TraceAttrServerPort = "server.port"
	// 旧/替代地址字段（步骤 14.2 断点 4）：server.address 缺失时按顺序回退。
	TraceAttrNetPeerName = "net.peer.name"
	TraceAttrNetPeerIP   = "net.peer.ip"
	TraceAttrPeerAddress = "peer.address"
	// K8s 资源属性（span resource attributes，类型为 resource；203 实测 100% 携带）：
	// 用于工作负载归属消歧（同名工作负载跨命名空间/集群）。
	TraceAttrK8sNamespace = "k8s.namespace.name"
	TraceAttrK8sCluster   = "k8s.cluster.name"
	TraceAttrK8sPod       = "k8s.pod.name"
)

// TraceServerAddress 按回退顺序取 span 中的数据库服务端地址（内存使用，不落日志）。
func TraceServerAddress(attrs map[string]string) string {
	for _, key := range []string{TraceAttrServerAddr, TraceAttrNetPeerName, TraceAttrNetPeerIP, TraceAttrPeerAddress} {
		if v := strings.TrimSpace(attrs[key]); v != "" {
			return v
		}
	}
	return ""
}

// TopologyNode 拓扑节点。
type TopologyNode struct {
	NodeID    string            `json:"node_id"`
	Name      string            `json:"name"`
	Type      string            `json:"type"`
	Labels    map[string]string `json:"labels,omitempty"`
	ErrorRate float64           `json:"error_rate,omitempty"`
	P95MS     float64           `json:"p95_ms,omitempty"`
}

// TopologyEdge 拓扑边。
type TopologyEdge struct {
	From      string  `json:"from"`
	To        string  `json:"to"`
	CallCount int64   `json:"call_count"`
	ErrorRate float64 `json:"error_rate,omitempty"`
}

// TopologySnapshot 服务/资源拓扑快照。
type TopologySnapshot struct {
	Nodes []TopologyNode `json:"nodes"`
	Edges []TopologyEdge `json:"edges"`
}

// CloudResource 云资源摘要（AssetDiscoveryPort 归一化结果）。
type CloudResource struct {
	ResourceID  string            `json:"resource_id"`
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	Region      string            `json:"region"`
	Status      string            `json:"status"`
	Labels      map[string]string `json:"labels,omitempty"`
	ProviderRef string            `json:"provider_ref,omitempty"`
}

// AlertRule 告警规则摘要。
type AlertRule struct {
	RuleID      string `json:"rule_id"`
	Name        string `json:"name"`
	Namespace   string `json:"namespace,omitempty"`
	Severity    string `json:"severity,omitempty"`
	Enabled     bool   `json:"enabled"`
	Description string `json:"description,omitempty"`
	// Metric / Operator / Threshold / WindowSeconds 为可选阈值字段，
	// 供 AI 规则体检判断阈值合理性；provider 不提供时省略。
	Metric    string   `json:"metric,omitempty"`
	Operator  string   `json:"operator,omitempty"`
	Threshold *float64 `json:"threshold,omitempty"`
	// Unit 来自 provider 规则策略（如 % / ms / MiB）；缺失时省略，用于阈值量纲核对。
	Unit          string            `json:"unit,omitempty"`
	WindowSeconds int               `json:"window_seconds,omitempty"`
	Labels        map[string]string `json:"labels,omitempty"`
	// ResourceCount 是规则关联资源/资源分组总数；0 表示云产品级或 provider 未返回。
	ResourceCount int `json:"resource_count,omitempty"`
	// Resources 是前若干个关联资源的维度样本（最多 3 条），用于按规则范围取数。
	Resources []map[string]string `json:"resources,omitempty"`
	// ResourceGroupIDs 是规则按资源分组关联时的分组 ID；
	// 这类规则 provider 只返回分组、不返回实例维度，需要由资源分组展开补全。
	ResourceGroupIDs []string `json:"resource_group_ids,omitempty"`
	// ResourceLevel / ProductName 来自 CES 规则：product 表示云产品级，dimension 表示子维度；
	// ProductName 形如 "SYS.RDS,rds_instance_id"，是云产品级规则唯一的维度线索。
	ResourceLevel string `json:"resource_level,omitempty"`
	ProductName   string `json:"product_name,omitempty"`
	// DimensionName 是规则维度名（从 ProductName 推导，如 rds_instance_id）。
	DimensionName string `json:"dimension_name,omitempty"`
}

// EvidenceRef 查询证据引用，供巡检与 AI 分析复用。
type EvidenceRef struct {
	EvidenceID      string
	TraceID         string
	AccountID       string
	EvidenceType    string
	Provider        string
	Collector       string
	QueryType       string
	QueryHash       string
	QueryParams     map[string]any
	ResourceID      string
	CloudResourceID string
	WindowStart     *time.Time
	WindowEnd       *time.Time
	CollectedAt     *time.Time
	Status          string
	Reason          string
	Summary         map[string]any
	Payload         json.RawMessage
	PayloadHash     string
	SchemaVersion   string
	Truncated       bool
	OriginalCount   *int
	// PayloadPurgedAt / PayloadPurgeReason 是留存治理元数据；payload 被清理后
	// evidence_id、hash、查询、窗口、状态等审计最小元数据仍保留。
	PayloadPurgedAt    *time.Time
	PayloadPurgeReason string
}

// EvidenceLink 证据与业务主体的关联（design §5.1）。
// SubjectType: alert / ai_session / ai_message / analysis_run / asset_resource；
// Relation: supporting / missing / context 等关联语义。
type EvidenceLink struct {
	LinkID      string
	EvidenceID  string
	SubjectType string
	SubjectID   string
	Relation    string
}
