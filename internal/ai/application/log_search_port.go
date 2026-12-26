package application

import "context"

// 批次 J5c：logs.search 对话工具端口（ops/ai-contract.md §10.12.1）。
// 自由日志检索，区别于 logs.query 的工作负载+证据锚点定点补查（后者见 §10.28）。

// LogSearchQuery logs.search 查询参数（已经过 buildLogSearchQuery 校验）。
type LogSearchQuery struct {
	AccountID   string
	Service     string
	Keyword     string
	TraceID     string
	MinSeverity string
	Minutes     int
	From        int64
	To          int64
	TimeLabel   string
	TimeSource  string
	Timezone    string
	Limit       int
}

// LogSearchEntry 单条日志（白名单字段；message 已截断，不含 labels）。
type LogSearchEntry struct {
	Timestamp int64  `json:"timestamp"`
	Level     string `json:"level"`
	Service   string `json:"service,omitempty"`
	Message   string `json:"message"`
	TraceID   string `json:"trace_id,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// LogSearchResult 日志检索结果。
type LogSearchResult struct {
	Status     string           `json:"status"`
	Reason     string           `json:"reason,omitempty"`
	EvidenceID string           `json:"evidence_id,omitempty"`
	Entries    []LogSearchEntry `json:"entries"`
}

// LogSearchPort 由 infrastructure/observability 适配器实现。
type LogSearchPort interface {
	Search(ctx context.Context, userID string, q LogSearchQuery) (*LogSearchResult, error)
}
