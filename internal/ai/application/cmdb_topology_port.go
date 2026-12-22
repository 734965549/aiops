package application

import "context"

// CMDB 拓扑/资源关系证据端口（AI 诊断第三段）。
// 与 observability 的 topology（服务调用拓扑）区分：证据类型固定为 cmdb_topology，
// 载荷来自 CMDB 资源关系（手工/云同步派生/AI 织网），按信任级过滤并由 Prompt 标注可信度。
const (
	EvidenceTypeCMDBTopology     = "cmdb_topology"
	CMDBTopologyEvidenceSchemaV1 = "ai.cmdb_topology.v1"
	evidenceToolCMDBTopology     = "evidence.cmdb_topology"
	cmdbTopologyDefaultMaxNodes  = 20
	cmdbTopologyDefaultMaxEdges  = 30
)

type CMDBTopologyQuery struct {
	ResourceID        string
	CloudResourceID   string
	AccountID         string
	Region            string
	CloudResourceType string
	ApplicationID     string
	MaxNodes          int
	MaxEdges          int
}

type CMDBTopologyNode struct {
	ResourceID        string `json:"resource_id"`
	Name              string `json:"name"`
	ApplicationID     string `json:"application_id,omitempty"`
	ApplicationName   string `json:"application_name,omitempty"`
	ResourceType      string `json:"resource_type,omitempty"`
	CloudResourceType string `json:"cloud_resource_type,omitempty"`
	CloudResourceID   string `json:"cloud_resource_id,omitempty"`
	Region            string `json:"region,omitempty"`
	SyncStatus        string `json:"sync_status,omitempty"`
	Source            string `json:"source,omitempty"`
	TrustLevel        string `json:"trust_level,omitempty"`
	Anchor            bool   `json:"anchor,omitempty"`
}

type CMDBTopologyEdge struct {
	EdgeID           string   `json:"edge_id"`
	SourceResourceID string   `json:"source_resource_id"`
	SourceName       string   `json:"source_name"`
	TargetResourceID string   `json:"target_resource_id"`
	TargetName       string   `json:"target_name"`
	RelationType     string   `json:"relation_type"`
	Origin           string   `json:"origin"`
	TrustLevel       string   `json:"trust_level"`
	EvidenceRefs     []string `json:"evidence_refs,omitempty"`
	AIRunID          string   `json:"ai_run_id,omitempty"`
	Confidence       *float64 `json:"confidence,omitempty"`
	ReasoningSummary string   `json:"reasoning_summary,omitempty"`
}

type CMDBTopologyResult struct {
	SchemaVersion           string             `json:"schema_version,omitempty"`
	EvidenceID              string             `json:"evidence_id,omitempty"`
	TraceID                 string             `json:"trace_id,omitempty"`
	Status                  string             `json:"status"`
	Reason                  string             `json:"reason,omitempty"`
	AnchorResourceID        string             `json:"anchor_resource_id,omitempty"`
	AnchorApplicationID     string             `json:"anchor_application_id,omitempty"`
	Nodes                   []CMDBTopologyNode `json:"nodes"`
	Edges                   []CMDBTopologyEdge `json:"edges"`
	Truncated               bool               `json:"truncated"`
	Limitations             []string           `json:"limitations,omitempty"`
	ExcludedHypothesisEdges int                `json:"excluded_hypothesis_edges,omitempty"`
	CollectedAt             int64              `json:"collected_at,omitempty"`
}

// CMDBTopologyPort 由 infrastructure/asset 适配 asset 上下文实现。
type CMDBTopologyPort interface {
	Get(ctx context.Context, userID string, q CMDBTopologyQuery) (*CMDBTopologyResult, error)
}

// CMDBTopologyEvidenceStore 持久化 CMDB 拓扑证据快照；未装配时 fail-closed 不签发证据。
type CMDBTopologyEvidenceStore interface {
	SaveCMDBTopology(ctx context.Context, query CMDBTopologyQuery, evidence *CMDBTopologyResult) error
}
