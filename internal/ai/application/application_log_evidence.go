package application

import "context"

// 应用日志证据类型（ai.application_log.v1，Slice 2）。
// 设计约束：vendor-neutral——SigNoz 是第一个真实后端，华为 LTS/APM 走同一
// 端口与证据模型；证据内容只保留诊断所需字段，日志正文一律脱敏截断后落库。

const ApplicationLogEvidenceSchemaVersion = "ai.application_log.v1"

// ApplicationLogEntry 单条应用日志的脱敏视图。
type ApplicationLogEntry struct {
	Timestamp   string `json:"timestamp"` // RFC3339，按后端原始时区保留
	Severity    string `json:"severity"`  // 后端原始级别文本（INFO/WARN/ERROR...）
	Service     string `json:"service"`   // 后端服务名（资源属性 service.name）
	TraceID     string `json:"trace_id,omitempty"`
	BodySummary string `json:"body_summary"` // 脱敏+截断后的正文摘要，原文不落库
}

// ApplicationLogQueryContext 记录本轮采集实际使用的查询口径，
// 供诊断事实与回放说明"证据覆盖了哪些服务、哪个窗口"。
type ApplicationLogQueryContext struct {
	ServiceCandidates       []string          `json:"service_candidates"`                  // 依赖/别名 + 会话 application_name 的去重候选
	ServiceCandidateSources map[string]string `json:"service_candidate_sources,omitempty"` // candidate -> cmdb_alias/cmdb_application/cmdb_resource/session_application_name
	// ServiceCandidateTrustLevels 候选来源边可信度（T0-T4，adr-cmdb-trust-provenance 决策 3）；
	// T1/T2 候选只是取证线索，回答引用其归属时必须标注"未验证/待确认"。
	ServiceCandidateTrustLevels map[string]string `json:"service_candidate_trust_levels,omitempty"`
	MatchedServices             []string          `json:"matched_services"` // 实际命中日志的服务
	WindowFrom              int64             `json:"window_from"`
	WindowTo                int64             `json:"window_to"`
	BackendProvider         string            `json:"backend_provider"`   // signoz / lts 等
	BackendAccountID        string            `json:"backend_account_id"` // 实际产生本快照的日志后端账号
	Limit                   int               `json:"limit,omitempty"`
}

// ApplicationLogEvidenceResult 应用日志证据结果；语义对齐其他证据类型：
// ok 状态必须有持久化 evidence_id；失败/降级只影响本证据，不污染主证据。
type ApplicationLogEvidenceResult struct {
	Status           string                      `json:"status"`
	EvidenceID       string                      `json:"evidence_id,omitempty"`
	SchemaVersion    string                      `json:"schema_version,omitempty"`
	Provider         string                      `json:"provider,omitempty"`
	AccountID        string                      `json:"account_id,omitempty"`
	TraceID          string                      `json:"trace_id,omitempty"`
	ResourceID       string                      `json:"resource_id,omitempty"`
	WindowStart      int64                       `json:"window_start,omitempty"`
	WindowEnd        int64                       `json:"window_end,omitempty"`
	CollectedAt      int64                       `json:"collected_at,omitempty"`
	OriginalCount    int                         `json:"original_count"`
	RetainedCount    int                         `json:"retained_count"`
	Entries          []ApplicationLogEntry       `json:"entries,omitempty"`
	Query            *ApplicationLogQueryContext `json:"query,omitempty"`
	Total            int                         `json:"total"`
	Truncated        bool                        `json:"truncated,omitempty"`
	Reason           string                      `json:"reason,omitempty"`
	Limitations      []string                    `json:"limitations,omitempty"`
	CollectionErrors []string                    `json:"collection_errors,omitempty"`
}

// ApplicationLogCollectQuery 采集请求：服务候选 + 窗口。
type ApplicationLogCollectQuery struct {
	ServiceCandidates       []string
	ServiceCandidateSources map[string]string
	// ServiceCandidateTrustLevels 候选来源边可信度（T0-T4），随证据落库供回答标注。
	ServiceCandidateTrustLevels map[string]string
	ResolutionLimitations       []string
	From                        int64
	To                          int64
	Limit                       int
}

// ApplicationLogEvidencePort 应用日志证据采集端口。
// 实现负责：账号发现、厂商查询、脱敏、快照 fail-closed 落库。
type ApplicationLogEvidencePort interface {
	CollectApplicationLogs(ctx context.Context, userID string, q ApplicationLogCollectQuery) (*ApplicationLogEvidenceResult, error)
}
