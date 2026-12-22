package evidence

import (
	"net"
	"strings"
)

// 调用链证据（证据完备性 design §6.4，P1-4b）：锚点窗口内命中本实例的 db span、
// 所属 trace 的入口与最长子 span。
//
// 安全口径：
// - server.address 原文不持久化（adr-cmdb-trust-provenance 决策 4 同口径）——只记录命中方式；
//   命中在采集内存阶段完成，完整 IP 不进 payload/Prompt/日志/审计。
// - 不采集 db.statement：call chain 的形状（入口/下游/时长）已足够定位，
//   SQL 内容以 postgres_activity 的摘要口径为准，避免扩大的敏感面。
// - 服务名/工作负载名是检索与比对素材；span 的身份佐证强度以 Corroboration 如实标注。

const TraceEvidenceSchemaV1 = "ai.trace_evidence.v1"

// db span 源侧身份佐证强度。
const (
	// TraceCorroborationK8sAttributes 表示该 span 由 k8s 资源属性过滤的查询命中：
	// span 携带 k8sattributes 打标的命名空间/工作负载身份（查询时归属，T3 级别佐证）。
	TraceCorroborationK8sAttributes = "k8s_attributes"
	// TraceCorroborationServiceNameOnly 表示该 span 仅经 service.name 过滤命中：
	// 服务名是应用自报，归属佐证停留在名称级（T2/T1）。
	TraceCorroborationServiceNameOnly = "service_name_only"
)

// 命中方式（server.address 如何被认定指向本实例）。绝不包含地址原文。
const (
	TraceMatchPrivateIPLiteral = "private_ip_literal"
	// TraceMatchServiceScope 表示非 RDS 场景的服务/工作负载级调用链检索（不依赖实例 IP 命中）。
	TraceMatchServiceScope = "service_scope"
)

// trace 证据附带的 limitation 稳定标识。
const (
	LimitationTraceNoServiceCandidates      = "trace_no_service_candidates"
	LimitationTraceInstanceIPUnknown        = "trace_instance_private_ip_unknown"
	LimitationTraceHostnameUnresolved       = "trace_server_address_hostname_unresolved"
	LimitationTraceNoDBSpansInWindow        = "no_db_spans_in_anchor_windows"
	LimitationTraceNoSpansInWindow          = "no_spans_in_anchor_windows"
	LimitationTraceExpansionBudgetExhausted = "trace_expansion_budget_exhausted"
	LimitationTraceSomeQueriesFailed        = "some_trace_queries_failed"
	LimitationTraceQueryBudgetExhausted     = "trace_query_budget_exhausted"
)

// TraceSpanRef 是 trace 内一个 span 的摘要（入口/最长子 span）。
type TraceSpanRef struct {
	SpanID     string `json:"span_id"`
	Service    string `json:"service"`
	Operation  string `json:"operation"`
	StartUnix  int64  `json:"start_unix,omitempty"`
	DurationMS int    `json:"duration_ms"`
	Error      bool   `json:"error,omitempty"`
}

// TraceDBSpan 是一条命中本实例的 db span 及其所属 trace 的定位信息。
type TraceDBSpan struct {
	TraceID    string `json:"trace_id"`
	SpanID     string `json:"span_id"`
	Service    string `json:"service"`
	Operation  string `json:"operation"`
	StartUnix  int64  `json:"start_unix"`
	DurationMS int    `json:"duration_ms"`
	Error      bool   `json:"error,omitempty"`
	DBSystem   string `json:"db_system,omitempty"`
	DBName     string `json:"db_name,omitempty"`
	ServerPort string `json:"server_port,omitempty"`
	// ServerAddressMatch 只记录命中方式（adr 决策 4：地址原文不持久化）。
	ServerAddressMatch string `json:"server_address_match"`
	// Corroboration 是源侧身份佐证强度（见常量）；QueriedNamespace/Workload 记录命中所用
	// 的 k8s 过滤身份（查询时归属），service_name_only 时为空。
	Corroboration   string `json:"corroboration"`
	SourceNamespace string `json:"source_namespace,omitempty"`
	SourceWorkload  string `json:"source_workload,omitempty"`
	// SourcePod 是 Pod 级 k8s 属性回退检索命中的 Pod 名。
	SourcePod string `json:"source_pod,omitempty"`
	// Entry/LongestChild 来自所属 trace 的扩展查询；扩展预算耗尽或查询失败时为空。
	Entry        *TraceSpanRef `json:"entry,omitempty"`
	LongestChild *TraceSpanRef `json:"longest_child,omitempty"`
}

// TraceEvidenceQueryContext 记录本轮检索口径，供回放与事实说明。
type TraceEvidenceQueryContext struct {
	ServiceCandidates       []string                      `json:"service_candidates,omitempty"`
	ServiceCandidateSources map[string]string             `json:"service_candidate_sources,omitempty"` // service_workload_binding / session_application_name
	WorkloadScopes          []ApplicationLogWorkloadScope `json:"workload_scopes,omitempty"`           // k8s 属性过滤身份（与日志同一结构）
	Windows                 []ApplicationLogWindow        `json:"windows,omitempty"`
	MatchBasis              string                        `json:"match_basis"` // private_ip_literal / 空=无法匹配
	QueriesIssued           int                           `json:"queries_issued,omitempty"`
	BackendProvider         string                        `json:"backend_provider,omitempty"`
	BackendAccountID        string                        `json:"backend_account_id,omitempty"`
}

// TraceEvidenceResult 是 trace 类型的独立证据快照；语义同其它维度证据：
// ok 且持久化成功才携带 evidence_id 进入诊断，失败只影响本证据。
type TraceEvidenceResult struct {
	Status           string                     `json:"status"`
	Reason           string                     `json:"reason,omitempty"`
	EvidenceID       string                     `json:"evidence_id,omitempty"`
	SchemaVersion    string                     `json:"schema_version,omitempty"`
	Provider         string                     `json:"provider,omitempty"`
	AccountID        string                     `json:"account_id,omitempty"`
	TraceID          string                     `json:"trace_id,omitempty"`
	ResourceID       string                     `json:"resource_id,omitempty"`
	InstanceID       string                     `json:"instance_id,omitempty"`
	WindowStart      int64                      `json:"window_start,omitempty"`
	WindowEnd        int64                      `json:"window_end,omitempty"`
	CollectedAt      int64                      `json:"collected_at,omitempty"`
	SourceEvidenceID string                     `json:"source_evidence_id,omitempty"`
	CollectionSource string                     `json:"collection_source"`
	OriginalCount    int                        `json:"original_count"`
	RetainedCount    int                        `json:"retained_count"`
	Truncated        bool                       `json:"truncated,omitempty"`
	Limitations      []string                   `json:"limitations,omitempty"`
	CollectionErrors []string                   `json:"collection_errors,omitempty"`
	Spans            []TraceDBSpan              `json:"spans,omitempty"`
	Query            *TraceEvidenceQueryContext `json:"query,omitempty"`
}

// SplitServerAddress 把 server.address 拆成主机与端口：处理 host:port 与 [v6]:port 形式；
// 不含端口时 port 为空。只做机械拆分，不做 DNS 解析。
func SplitServerAddress(address string) (host, port string) {
	address = strings.TrimSpace(address)
	if address == "" {
		return "", ""
	}
	if strings.HasPrefix(address, "[") {
		if end := strings.Index(address, "]"); end >= 0 {
			host = address[1:end]
			if rest := address[end+1:]; strings.HasPrefix(rest, ":") {
				port = rest[1:]
			}
			return host, port
		}
	}
	if idx := strings.LastIndex(address, ":"); idx > 0 && !strings.Contains(address[idx+1:], "]") {
		// 多冒号且无方括号视为裸 IPv6，不拆端口。
		if strings.Count(address, ":") == 1 {
			return address[:idx], address[idx+1:]
		}
		return address, ""
	}
	return address, ""
}

// IsIPLiteral 判断主机部分是否为 IP 字面量（v4/v6），用于区分字面量命中与域名形式。
func IsIPLiteral(host string) bool {
	return net.ParseIP(strings.TrimSpace(host)) != nil
}

// TraceEvidenceCollectQuery 是 trace 证据的采集输入（P1-4b）。
// ServiceCandidates/WorkloadScopes 由采集编排从 workload_resolution 证据与会话自报派生；
// 实例匹配坐标（私网 IP）不在此处——由采集器经端口在内存阶段解析，绝不持久化。
type TraceEvidenceCollectQuery struct {
	AccountID  string
	Region     string
	InstanceID string
	ResourceID string
	From       int64
	To         int64
	Limit      int
	// Anchors 是事务开启时刻等时间锚点（与应用日志同一派生）；为空时整窗口检索。
	Anchors             []ApplicationLogAnchor
	AnchorWindowSeconds int
	// ServiceCandidates 是 service.name 过滤候选；来源只用于证据标注，不影响检索行为。
	ServiceCandidates       []string
	ServiceCandidateSources map[string]string
	// WorkloadScopes 是 k8s 资源属性过滤身份（与日志同一结构，工作负载级过滤；Pod 名只入证据上下文）。
	WorkloadScopes []ApplicationLogWorkloadScope
	// ResolutionLimitations 是候选派生阶段（CMDB/别名解析）已产生的 limitation，
	// 与应用日志同一口径透传进证据 limitations，供覆盖度缺口码映射。
	ResolutionLimitations []string
	// ServiceScope 为 true 时启用服务/工作负载级调用链检索（非 RDS 场景）：
	// 不要求实例私网 IP 坐标，返回命中的服务/工作负载 span（ServerAddressMatch=service_scope）。
	ServiceScope bool
}
