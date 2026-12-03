package application

import "context"

const (
	PostgresEvidenceSchemaV1     = "ai.postgres_activity.v1"
	PostgresLockEvidenceSchemaV1 = "ai.postgres_lock.v1"
)

// PostgresEvidenceQuery 指定一个已解析 RDS 实例和历史窗口，不允许自由连接地址或 SQL。
type PostgresEvidenceQuery struct {
	AccountID  string `json:"account_id"`
	Region     string `json:"region"`
	ProjectID  string `json:"project_id"`
	InstanceID string `json:"instance_id"`
	ResourceID string `json:"-"`
	From       int64  `json:"from"`
	To         int64  `json:"to"`
	Limit      int    `json:"limit"`
}

type PostgresSession struct {
	SampleTime               string `json:"sample_time,omitempty"`
	BlockedProcessID         string `json:"blocked_process_id,omitempty"`
	DatabaseName             string `json:"database_name,omitempty"`
	SessionID                int32  `json:"session_id"`
	UserHash                 string `json:"user_hash,omitempty"`
	AppName                  string `json:"app_name,omitempty"`
	ClientAddress            string `json:"client_address,omitempty"`
	SessionStartTime         string `json:"session_start_time,omitempty"`
	TransactionStartTime     string `json:"transaction_start_time,omitempty"`
	TransactionExecutionTime int32  `json:"transaction_execution_time,omitempty"`
	QueryStartTime           string `json:"query_start_time,omitempty"`
	StateChangeTime          string `json:"state_change_time,omitempty"`
	WaitEventType            string `json:"wait_event_type,omitempty"`
	WaitEventName            string `json:"wait_event_name,omitempty"`
	SessionStatus            string `json:"session_status,omitempty"`
	QueryID                  string `json:"query_id,omitempty"`
	SQLHash                  string `json:"sql_hash,omitempty"`
	SQLOperation             string `json:"sql_operation,omitempty"`
	SQLSummary               string `json:"sql_summary,omitempty"`
	ProcessType              string `json:"process_type,omitempty"`
}

type PostgresWaitEvent struct {
	SampleTime    string `json:"sample_time,omitempty"`
	Count         int32  `json:"count"`
	SessionStatus string `json:"session_status,omitempty"`
	WaitEventType string `json:"wait_event_type,omitempty"`
	WaitEventName string `json:"wait_event_name,omitempty"`
}

type PostgresTopSQL struct {
	SampleTime   string `json:"sample_time,omitempty"`
	Count        int32  `json:"count"`
	DatabaseName string `json:"database_name,omitempty"`
	UserHash     string `json:"user_hash,omitempty"`
	QueryID      string `json:"query_id,omitempty"`
	SQLHash      string `json:"sql_hash,omitempty"`
	SQLOperation string `json:"sql_operation,omitempty"`
	SQLSummary   string `json:"sql_summary,omitempty"`
}

// PostgresLockParty 是锁阻塞边的一侧。Captured=false 表示阻塞者 PID 由
// blocked_process_id 直接证明，但该会话本身未落在本次历史会话采样页内。
type PostgresLockParty struct {
	PID           int32  `json:"pid"`
	Captured      bool   `json:"captured"`
	SessionStatus string `json:"session_status,omitempty"`
	WaitEventType string `json:"wait_event_type,omitempty"`
	WaitEventName string `json:"wait_event_name,omitempty"`
	AppName       string `json:"app_name,omitempty"`
	QueryID       string `json:"query_id,omitempty"`
}

// PostgresLockEdge 是一条规范化 blocked -> blocking 关系。
// LockMode/Object* 为版本化模板预留字段；RDS 历史会话 API 当前不返回这些细节，
// 空值必须按未知处理，不得由模型或平台臆造。
type PostgresLockEdge struct {
	SampleTime   string            `json:"sample_time,omitempty"`
	DatabaseName string            `json:"database_name,omitempty"`
	Blocked      PostgresLockParty `json:"blocked"`
	Blocking     PostgresLockParty `json:"blocking"`
	LockMode     string            `json:"lock_mode,omitempty"`
	ObjectType   string            `json:"object_type,omitempty"`
	ObjectName   string            `json:"object_name,omitempty"`
}

// PostgresLockEvidenceResult 是 postgres_lock 类型的独立证据快照。
// 当前首版从 RDS 历史会话 blocked_process_id 派生，不执行数据库直连或自由 SQL。
type PostgresLockEvidenceResult struct {
	Status           string             `json:"status"`
	Reason           string             `json:"reason,omitempty"`
	EvidenceID       string             `json:"evidence_id,omitempty"`
	SchemaVersion    string             `json:"schema_version,omitempty"`
	Provider         string             `json:"provider,omitempty"`
	TraceID          string             `json:"trace_id,omitempty"`
	ProjectID        string             `json:"project_id,omitempty"`
	ResourceID       string             `json:"resource_id,omitempty"`
	InstanceID       string             `json:"instance_id,omitempty"`
	WindowStart      int64              `json:"window_start,omitempty"`
	WindowEnd        int64              `json:"window_end,omitempty"`
	CollectedAt      int64              `json:"collected_at,omitempty"`
	OriginalCount    int                `json:"original_count"`
	RetainedCount    int                `json:"retained_count"`
	Truncated        bool               `json:"truncated,omitempty"`
	SourceEvidenceID string             `json:"source_evidence_id,omitempty"`
	CollectionSource string             `json:"collection_source"`
	Limitations      []string           `json:"limitations,omitempty"`
	MissingEvidence  []string           `json:"missing_evidence,omitempty"`
	CollectionErrors []string           `json:"collection_errors,omitempty"`
	Edges            []PostgresLockEdge `json:"edges,omitempty"`
}

type PostgresEvidenceResult struct {
	Status              string              `json:"status"`
	Reason              string              `json:"reason,omitempty"`
	EvidenceID          string              `json:"evidence_id,omitempty"`
	SchemaVersion       string              `json:"schema_version,omitempty"`
	Provider            string              `json:"provider,omitempty"`
	TraceID             string              `json:"trace_id,omitempty"`
	ProjectID           string              `json:"project_id,omitempty"`
	ResourceID          string              `json:"resource_id,omitempty"`
	InstanceID          string              `json:"instance_id,omitempty"`
	WindowStart         int64               `json:"window_start,omitempty"`
	WindowEnd           int64               `json:"window_end,omitempty"`
	CollectedAt         int64               `json:"collected_at,omitempty"`
	OriginalCount       int                 `json:"original_count"`
	RetainedCount       int                 `json:"retained_count"`
	Truncated           bool                `json:"truncated,omitempty"`
	SessionTotalCount   int32               `json:"session_total_count"`
	// SessionResourceMatches 采集时内存阶段私网 IP 精确匹配结果（adr-cmdb-trust-provenance 决策 4）。
	// 只记录命中的资源业务 ID 与匹配方式；完整客户端 IP 永不落库。
	SessionResourceMatches []SessionResourceMatch `json:"session_resource_matches,omitempty"`
	WaitEventTotalCount int32               `json:"wait_event_total_count"`
	TopSQLTotalCount    int32               `json:"top_sql_total_count"`
	MissingEvidence     []string            `json:"missing_evidence,omitempty"`
	CollectionErrors    []string            `json:"collection_errors,omitempty"`
	Sessions            []PostgresSession   `json:"sessions,omitempty"`
	WaitEvents          []PostgresWaitEvent `json:"wait_events,omitempty"`
	TopSQL              []PostgresTopSQL    `json:"top_sql,omitempty"`
	// LockEvidence 是独立的 postgres_lock 快照，运行时随诊断/模型输入传递；
	// 不嵌入 postgres_activity payload，避免同一证据在两处 payload 中重复定义。
	LockEvidence *PostgresLockEvidenceResult `json:"-"`
	// DBLogEvidence 是独立的 postgres_db_log 快照（RDS 慢日志/错误日志），
	// 与 lock 遵循同一独立快照语义，不嵌入 activity payload。
	DBLogEvidence *PostgresDBLogEvidenceResult `json:"-"`
	// ApplicationLogEvidence 是独立的 application_log 快照（厂商中立应用日志），
	// 遵循同一独立快照语义，不嵌入 activity payload。
	ApplicationLogEvidence *ApplicationLogEvidenceResult `json:"-"`
}

// PostgresEvidencePort 由 RDS/DAS 或固定只读适配器实现，业务失败以 Status 表达。
type PostgresEvidencePort interface {
	Collect(ctx context.Context, userID string, q PostgresEvidenceQuery) (*PostgresEvidenceResult, error)
}

// PostgresEvidenceStore 持久化即将进入诊断和模型输入的现场快照。
type PostgresEvidenceStore interface {
	SavePostgres(ctx context.Context, query PostgresEvidenceQuery, evidence *PostgresEvidenceResult) error
	SavePostgresLock(ctx context.Context, query PostgresEvidenceQuery, evidence *PostgresLockEvidenceResult) error
	SavePostgresDBLog(ctx context.Context, query PostgresEvidenceQuery, evidence *PostgresDBLogEvidenceResult) error
	SaveApplicationLog(ctx context.Context, query PostgresEvidenceQuery, evidence *ApplicationLogEvidenceResult) error
}

// SessionResourceMatch 是"会话来自资源 R"的 T3 级网络身份证据（决策 4）。
type SessionResourceMatch struct {
	ResourceID   string `json:"resource_id"`
	ResourceName string `json:"resource_name,omitempty"`
	MatchMethod  string `json:"match_method"` // private_ip_exact
	MatchedAt    int64  `json:"matched_at"`
	SessionCount int    `json:"session_count"`
}
