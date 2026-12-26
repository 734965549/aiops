package application

import "context"

// 批次 J5d：traces.search / topology.get 对话工具端口（ops/ai-contract.md §10.12.1/§10.12.2）。
// 自由链路检索与服务拓扑快照——cloud.traces.query / cloud.topology.get 规划愿景的实现
// （命名映射裁决见契约 §10.12.2，不注册 cloud.* 别名）。

// TraceSearchQuery traces.search 查询参数（已经过 buildTraceSearchQuery 校验）。
type TraceSearchQuery struct {
	AccountID    string
	Service      string
	Operation    string
	TraceID      string
	ErrorOnly    bool
	MinLatencyMS int
	Minutes      int
	From         int64
	To           int64
	TimeLabel    string
	TimeSource   string
	Timezone     string
	Limit        int
}

// TraceSearchSpan 单条 span（白名单字段；不含 attributes——server.address IP 边界）。
type TraceSearchSpan struct {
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
}

// TraceSearchResult 链路检索结果。
type TraceSearchResult struct {
	Status     string            `json:"status"`
	Reason     string            `json:"reason,omitempty"`
	EvidenceID string            `json:"evidence_id,omitempty"`
	Spans      []TraceSearchSpan `json:"spans"`
}

// TraceSearchPort 由 infrastructure/observability 适配器实现。
type TraceSearchPort interface {
	Search(ctx context.Context, userID string, q TraceSearchQuery) (*TraceSearchResult, error)
}

// TopologyGetQuery topology.get 查询参数。
type TopologyGetQuery struct {
	AccountID     string
	ApplicationID string
	Minutes       int
	From          int64
	To            int64
	TimeLabel     string
	TimeSource    string
	Timezone      string
}

// TopologyGetNode / TopologyGetEdge 拓扑节点与边（白名单字段；不含 node labels）。
type TopologyGetNode struct {
	NodeID    string  `json:"node_id"`
	Name      string  `json:"name"`
	Type      string  `json:"type"`
	ErrorRate float64 `json:"error_rate,omitempty"`
	P95MS     float64 `json:"p95_ms,omitempty"`
}

type TopologyGetEdge struct {
	From      string  `json:"from"`
	To        string  `json:"to"`
	CallCount int64   `json:"call_count"`
	ErrorRate float64 `json:"error_rate,omitempty"`
}

// TopologyGetResult 拓扑快照结果。
type TopologyGetResult struct {
	Status     string            `json:"status"`
	Reason     string            `json:"reason,omitempty"`
	EvidenceID string            `json:"evidence_id,omitempty"`
	Nodes      []TopologyGetNode `json:"nodes"`
	Edges      []TopologyGetEdge `json:"edges"`
	Truncated  bool              `json:"truncated,omitempty"`
}

// TopologyGetPort 由 infrastructure/observability 适配器实现。
type TopologyGetPort interface {
	Get(ctx context.Context, userID string, q TopologyGetQuery) (*TopologyGetResult, error)
}
