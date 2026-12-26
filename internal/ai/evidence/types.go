// Package evidence 是 AI 证据 payload 类型族的中立归属（adr-ai-diagnosis-engine-v2 决策 2：
// PG 现有结果类型原样作为 payload，不改内部实现）。
// 类型从 internal/ai/application 迁移至此以便场景包（internal/ai/scenario/*）
// 不依赖旧引擎即可消费证据；application 以类型别名保持全部既有引用编译兼容，
// 迁移期零行为变化，stage 6 清理时统一改引用。
package evidence

const (
	PostgresEvidenceSchemaV1          = "ai.postgres_activity.v1"
	PostgresEvidenceSchemaV2          = "ai.postgres_activity.v2"
	PostgresLockEvidenceSchemaV1      = "ai.postgres_lock.v1"
	PostgresTopSQLEvidenceSchemaV1    = "ai.postgres_top_sql.v1"
	PostgresWaitEventEvidenceSchemaV1 = "ai.postgres_wait_events.v1"
)

// PostgresEvidenceQuery 指定一个已解析 RDS 实例和历史窗口，不允许自由连接地址或 SQL。
type PostgresEvidenceQuery struct {
	AccountID  string `json:"account_id"`
	Region     string `json:"region"`
	ProjectID  string `json:"project_id"`
	InstanceID string `json:"instance_id"`
	ResourceID string `json:"resource_id,omitempty"`
	From       int64  `json:"from"`
	To         int64  `json:"to"`
	Limit      int    `json:"limit"`
	// AppLogHints 由场景提供应用日志检索提示（P0-5）；随作业载荷持久化，缺失时沿用旧行为。
	AppLogHints *ApplicationLogSearchHints `json:"app_log_hints,omitempty"`
	// SkipLogs 表示用户未选择“包含日志”：跳过应用日志、数据库日志与调用链采集
	//（步骤 9 让 alert 分析弹窗的 include_logs=false 真正生效）；默认 false 保持既有行为。
	SkipLogs bool `json:"skip_logs,omitempty"`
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
	Status            string `json:"status"`
	Reason            string `json:"reason,omitempty"`
	EvidenceID        string `json:"evidence_id,omitempty"`
	SchemaVersion     string `json:"schema_version,omitempty"`
	Provider          string `json:"provider,omitempty"`
	TraceID           string `json:"trace_id,omitempty"`
	ProjectID         string `json:"project_id,omitempty"`
	ResourceID        string `json:"resource_id,omitempty"`
	InstanceID        string `json:"instance_id,omitempty"`
	WindowStart       int64  `json:"window_start,omitempty"`
	WindowEnd         int64  `json:"window_end,omitempty"`
	CollectedAt       int64  `json:"collected_at,omitempty"`
	OriginalCount     int    `json:"original_count"`
	RetainedCount     int    `json:"retained_count"`
	Truncated         bool   `json:"truncated,omitempty"`
	SessionTotalCount int32  `json:"session_total_count"`
	// SessionResourceMatches 采集时内存阶段私网 IP 精确匹配结果（adr-cmdb-trust-provenance 决策 4）。
	// 只记录命中的资源业务 ID 与匹配方式；完整客户端 IP 永不落库。
	SessionResourceMatches []SessionResourceMatch `json:"session_resource_matches,omitempty"`
	WaitEventTotalCount    int32                  `json:"wait_event_total_count"`
	TopSQLTotalCount       int32                  `json:"top_sql_total_count"`
	MissingEvidence        []string               `json:"missing_evidence,omitempty"`
	CollectionErrors       []string               `json:"collection_errors,omitempty"`
	// Limitations 记录不阻断采集但会影响解释的确定性边界，例如实例时区不可得时按 UTC 解析。
	Limitations []string            `json:"limitations,omitempty"`
	Sessions    []PostgresSession   `json:"sessions,omitempty"`
	WaitEvents  []PostgresWaitEvent `json:"wait_events,omitempty"`
	TopSQL      []PostgresTopSQL    `json:"top_sql,omitempty"`
	// v2 生命周期视图：同一 pid 跨采样合并为一条记录；v1 兼容读取仍使用 Sessions。
	SessionLifecycles []PostgresSessionLifecycle `json:"session_lifecycles,omitempty"`
	SessionRounds     []PostgresSessionRound     `json:"session_rounds,omitempty"`
	// SourceSessionSampleCount 是聚合前的原始采样行数；Original/RetainedCount 在 v2 表示生命周期数。
	SourceSessionSampleCount int `json:"source_session_sample_count,omitempty"`
	// HasLockWaitSignal 在定稿裁剪前计算，避免会话裁剪后丢失“曾出现锁信号”的事实。
	HasLockWaitSignal bool `json:"has_lock_wait_signal,omitempty"`
	// PullLimit 是本次历史会话/维度分页拉取的平台行数上限（采集器规范化后的有效值）。
	PullLimit int `json:"pull_limit,omitempty"`
	// SampleTimeTimezone 是成功解析到的 RDS 实例时区（如 UTC+08:00）。
	// 采集器成功取得该值时，无时区时间字段会规范化为带 offset 的 RFC3339；为空时旧口径按 UTC 解析并在 limitations 留痕。
	SampleTimeTimezone string `json:"sample_time_timezone,omitempty"`
	// CoveredWindowStart/End 是已拉取会话样本实际覆盖的时间范围（Unix 秒）。
	CoveredWindowStart int64 `json:"covered_window_start,omitempty"`
	CoveredWindowEnd   int64 `json:"covered_window_end,omitempty"`
	// TopSQL/WaitEvent 证据独立持久化，运行时随诊断/模型输入传递；不嵌入 activity payload。
	TopSQLEvidence    *PostgresTopSQLEvidenceResult    `json:"-"`
	WaitEventEvidence *PostgresWaitEventEvidenceResult `json:"-"`
	// LockEvidence 是独立的 postgres_lock 快照，运行时随诊断/模型输入传递；
	// 不嵌入 postgres_activity payload，避免同一证据在两处 payload 中重复定义。
	LockEvidence *PostgresLockEvidenceResult `json:"-"`
	// DBLogEvidence 是独立的 postgres_db_log 快照（RDS 慢日志/错误日志），
	// 与 lock 遵循同一独立快照语义，不嵌入 activity payload。
	DBLogEvidence *PostgresDBLogEvidenceResult `json:"-"`
	// WorkloadResolutionEvidence 是独立的 workload_resolution 快照（连接来源 → 工作负载，P1-2），
	// 遵循同一独立快照语义，不嵌入 activity payload；完整客户端 IP 不进入该快照。
	WorkloadResolutionEvidence *WorkloadResolutionEvidenceResult `json:"-"`
	// ApplicationLogEvidence 是独立的 application_log 快照（厂商中立应用日志），
	// 遵循同一独立快照语义，不嵌入 activity payload。
	ApplicationLogEvidence *ApplicationLogEvidenceResult `json:"-"`
	// TraceEvidence 是独立的 trace 快照（事务开启时刻调用链，P1-4b），
	// 遵循同一独立快照语义，不嵌入 activity payload；server.address 原文不进入该快照。
	TraceEvidence *TraceEvidenceResult `json:"-"`
	// K8sWorkloadEventsEvidence 是独立的 k8s_workload_events 快照（工作负载事件/rollout，
	// change_events 的 K8s 侧切片），遵循同一独立快照语义，不嵌入 activity payload。
	K8sWorkloadEventsEvidence *K8sWorkloadEventsResult `json:"-"`
}

// SessionResourceMatch 是"会话来自资源 R"的 T3 级网络身份证据（决策 4）。
type SessionResourceMatch struct {
	ResourceID   string `json:"resource_id"`
	ResourceName string `json:"resource_name,omitempty"`
	MatchMethod  string `json:"match_method"` // private_ip_exact
	MatchedAt    int64  `json:"matched_at"`
	SessionCount int    `json:"session_count"`
}

// 指标证据状态枚举，随 payload.evidence.status 返回给 provider。
const (
	EvidenceStatusOK               = "ok"
	EvidenceStatusError            = "error"
	EvidenceStatusSkipped          = "skipped"
	EvidenceStatusPermissionDenied = "permission_denied"
	EvidenceStatusUnsupported      = "unsupported"
)

// MetricEvidenceQuery 一次只读指标取数请求（provider 无关）。
type MetricEvidenceQuery struct {
	AccountID       string            `json:"account_id"`
	Region          string            `json:"region"`
	ProjectID       string            `json:"project_id,omitempty"`
	Namespace       string            `json:"namespace"`
	Metric          string            `json:"metric"`
	Dimensions      map[string]string `json:"dimensions"`
	From            int64             `json:"from"` // Unix 秒
	To              int64             `json:"to"`   // Unix 秒
	Period          int               `json:"period"`
	Aggregator      string            `json:"aggregator"`
	ResourceID      string            `json:"resource_id,omitempty"`
	CloudResourceID string            `json:"cloud_resource_id,omitempty"`
	// Threshold / Operator 来自告警结构化条件，用于统计破限点与生成阈值参考线；
	// 缺失时仍可取数，只是不计算 breach_points。
	Threshold *float64 `json:"threshold,omitempty"`
	Operator  string   `json:"operator,omitempty"`
}

// MetricEvidenceBreachWindow 是全量点序列在降采样前推导出的连续越限片段。
// Start/End 分别为片段首个/最后一个越限点 Unix 秒；作为可选紧凑摘要持久化后，
// 即使 points 后续按 prompt 上限降采样，破限轮次仍能按真实全量输入回放。
type MetricEvidenceBreachWindow struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
}

// MetricEvidence 单条指标序列的证据摘要。
type MetricEvidence struct {
	Namespace string   `json:"namespace"`
	Metric    string   `json:"metric"`
	Unit      string   `json:"unit"`
	Threshold *float64 `json:"threshold,omitempty"`
	Operator  string   `json:"operator,omitempty"`
	First     *float64 `json:"first,omitempty"`
	Peak      *float64 `json:"peak,omitempty"`
	// PeakAt 是峰值时刻（Unix 秒），基于全量序列计算，降采样后仍保留。
	PeakAt *int64 `json:"peak_at,omitempty"`
	// PeakAtLocal 是峰值时刻的证据时区文本，便于模型直接引用时段。
	PeakAtLocal  string   `json:"peak_at_local,omitempty"`
	Last         *float64 `json:"last,omitempty"`
	BreachPoints int      `json:"breach_points,omitempty"`
	// BreachDurationSeconds / LongestBreachSeconds 是按查询 period 聚合口径推算的累计/最长越限时长，
	// BreachEpisodes 是连续越限片段数；三者只反映 period 粒度下的持续性与频次，不等同原始采样窗口。
	BreachDurationSeconds int64 `json:"breach_duration_seconds,omitempty"`
	LongestBreachSeconds  int64 `json:"longest_breach_seconds,omitempty"`
	BreachEpisodes        int   `json:"breach_episodes,omitempty"`
	// BreachByHour 是按证据时区统计的 24 小时越限点分布，index 0-23 对应本地 0-23 时。
	// BreachTopHours 是越限点最多的小时摘要（最多 3 个小时）。
	BreachByHour   []int  `json:"breach_by_hour,omitempty"`
	BreachTopHours string `json:"breach_top_hours,omitempty"`
	// BreachDays 是出现越限的本地自然日数（同一自然日多次越限只计一次）。
	BreachDays int `json:"breach_days,omitempty"`
	// BreachFirstAt / BreachFirstAtLocal 是首个越限时刻（Unix 秒与证据时区文本）。
	BreachFirstAt      *int64 `json:"breach_first_at,omitempty"`
	BreachFirstAtLocal string `json:"breach_first_at_local,omitempty"`
	// BreachWindows 由 finalize 在降采样前填充；历史快照、fixture 或未经 finalize 的结果
	// 仍可按 Points 回退推导。
	BreachWindows []MetricEvidenceBreachWindow `json:"breach_episode_windows,omitempty"`
	Points        [][2]float64                 `json:"points,omitempty"` // [ts 秒, 值]
	Labels        map[string]string            `json:"labels,omitempty"`
	EvidenceID    string                       `json:"evidence_id,omitempty"`
}

// MetricEvidenceSampling 描述定稿前的降采样口径。
type MetricEvidenceSampling struct {
	Strategy           string `json:"strategy"`
	MaxPointsPerSeries int    `json:"max_points_per_series"`
}

// MetricEvidenceResult 取数结果；status 非 ok 时 Metrics 为空且 Reason 说明原因。
type MetricEvidenceResult struct {
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
	EvidenceID string `json:"evidence_id,omitempty"`
	// Purpose 记录本快照用途（alert_metric/resource_saturation/metric_periodicity/process_metrics）；
	// 会话级证据复用读回信封时据此恢复 Purpose，避免缺失证据被误判。
	Purpose         string `json:"purpose,omitempty"`
	SchemaVersion   string `json:"schema_version,omitempty"`
	Provider        string `json:"provider,omitempty"`
	TraceID         string `json:"trace_id,omitempty"`
	ProjectID       string `json:"project_id,omitempty"`
	ResourceID      string `json:"resource_id,omitempty"`
	CloudResourceID string `json:"cloud_resource_id,omitempty"`
	WindowStart     int64  `json:"window_start,omitempty"`
	WindowEnd       int64  `json:"window_end,omitempty"`
	CollectedAt     int64  `json:"collected_at,omitempty"`
	// Timezone 是本结果中本地时间文本与 breach_by_hour 使用的时区。
	Timezone      string                  `json:"timezone,omitempty"`
	Period        int                     `json:"period,omitempty"`
	Aggregator    string                  `json:"aggregator,omitempty"`
	OriginalCount int                     `json:"original_count"`
	RetainedCount int                     `json:"retained_count"`
	Truncated     bool                    `json:"truncated,omitempty"`
	Sampling      *MetricEvidenceSampling `json:"sampling,omitempty"`
	Metrics       []MetricEvidence        `json:"metrics,omitempty"`
}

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
	// MatchedKeyword 是命中的场景白名单关键字（P0-5；未启用关键字检索或未命中时为空）。
	MatchedKeyword string `json:"matched_keyword,omitempty"`
	// MatchedWorkload 是工作负载锚定检索（P1-4）命中的工作负载标签（namespace/kind/name）；
	// 为空表示该条目来自 service.name 精确候选路径。该标注在查询时确定，不依赖响应投影。
	MatchedWorkload string `json:"matched_workload,omitempty"`
	// MatchedPod 是 Pod 级 k8s 属性回退检索命中的 Pod 名（无 k8sattributes 工作负载级
	// 过滤或工作负载级零命中时尝试）；为空表示非 Pod 级检索命中。
	MatchedPod string `json:"matched_pod,omitempty"`
	// BackendProvider/BackendAccountID 是条目级后端归属（批次 F6c 多后端联邦）：
	// 联邦合并快照中条目可能来自同数据范围指纹组内的不同后端，逐条归属供回放与审计核对；
	// 单后端采集同样填充，旧快照无此字段按顶层归属理解。
	BackendProvider  string `json:"backend_provider,omitempty"`
	BackendAccountID string `json:"backend_account_id,omitempty"`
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
	WindowFrom                  int64             `json:"window_from"`
	WindowTo                    int64             `json:"window_to"`
	BackendProvider             string            `json:"backend_provider"`   // signoz / lts 等
	BackendAccountID            string            `json:"backend_account_id"` // 实际产生本快照的日志后端账号
	Limit                       int               `json:"limit,omitempty"`
	// 以下为 P0-5 增量（omitempty）：锚点窗口、最低级别、关键字白名单与实际发出的查询数。
	Windows       []ApplicationLogWindow `json:"windows,omitempty"`
	MinSeverity   string                 `json:"min_severity,omitempty"`
	Keywords      []string               `json:"keywords,omitempty"`
	QueriesIssued int                    `json:"queries_issued,omitempty"`
	// WorkloadScopes 是本轮实际使用的工作负载锚定检索范围（P1-4），含 Pod 名供回放核对。
	WorkloadScopes []ApplicationLogWorkloadScope `json:"workload_scopes,omitempty"`
	// Backends 是本轮联邦采集的逐后端账本（批次 F6c）：每个被查询后端一行，
	// 记录其贡献/空/失败状态；顶层 backend_account_id 仍为主归属（确定性序第一个贡献后端），
	// 联邦组内全部后端共享同一数据范围指纹（owner_team+regions），对象级校验语义不放大。
	Backends []ApplicationLogBackendContribution `json:"backends,omitempty"`
}

// ApplicationLogBackendContribution 逐后端贡献账本（批次 F6c）。
type ApplicationLogBackendContribution struct {
	Provider  string `json:"provider"`
	AccountID string `json:"account_id"`
	// status: ok（有贡献条目）/ empty（查询成功零条目）/ failed（查询失败或不完整）。
	Status  string `json:"status"`
	Entries int    `json:"entries"`
	Queries int    `json:"queries,omitempty"`
}

// ApplicationLogWindow 是一次锚点检索窗口（Unix 秒）；Label 说明锚点来源（如 pid 的事务开始时刻）。
type ApplicationLogWindow struct {
	From  int64  `json:"from"`
	To    int64  `json:"to"`
	Label string `json:"label,omitempty"`
}

// ApplicationLogWorkloadScope 是一个工作负载锚定检索范围（证据完备性 P1-4）：
// 用 k8sattributes 资源属性按“命名空间 + 工作负载类型属性”过滤日志，不依赖任何自报名称。
// PodName 只记录进证据查询上下文供回放核对，不作为过滤条件（工作负载级窗口需要覆盖同工作负载全部 Pod）。
type ApplicationLogWorkloadScope struct {
	Namespace    string `json:"namespace"`
	WorkloadKind string `json:"workload_kind"`
	WorkloadName string `json:"workload_name"`
	PodName      string `json:"pod_name,omitempty"`
}

// Label 返回该范围的稳定展示标签（namespace/kind/name）。
func (s ApplicationLogWorkloadScope) Label() string {
	return s.Namespace + "/" + s.WorkloadKind + "/" + s.WorkloadName
}

// k8sWorkloadAttributeKeys 把工作负载类型映射到 k8sattributes 资源属性键（OTel 语义约定）。
var k8sWorkloadAttributeKeys = map[string]string{
	"Deployment":  "k8s.deployment.name",
	"StatefulSet": "k8s.statefulset.name",
	"DaemonSet":   "k8s.daemonset.name",
	"Job":         "k8s.job.name",
	"CronJob":     "k8s.cronjob.name",
}

// ResourceAttributes 返回该范围的日志资源属性过滤条件；类型无法映射或字段不全时返回 nil（不可检索）。
func (s ApplicationLogWorkloadScope) ResourceAttributes() map[string]string {
	key, ok := k8sWorkloadAttributeKeys[s.WorkloadKind]
	if !ok || s.Namespace == "" || s.WorkloadName == "" {
		return nil
	}
	return map[string]string{"k8s.namespace.name": s.Namespace, key: s.WorkloadName}
}

// PodResourceAttributes 返回 Pod 级 k8s 资源属性过滤条件；PodName 或 Namespace 缺失时返回 nil。
// 仅在需要 Pod 级观测回退（工作负载属性缺失/工作负载级零命中）时使用。
func (s ApplicationLogWorkloadScope) PodResourceAttributes() map[string]string {
	if s.Namespace == "" || s.PodName == "" {
		return nil
	}
	return map[string]string{"k8s.namespace.name": s.Namespace, "k8s.pod.name": s.PodName}
}

// ApplicationLogAnchor 是应用日志检索的时间锚点：围绕诊断关心的时刻（事务开启、进入 idle、最后一次观测）取窗口。
type ApplicationLogAnchor struct {
	Unix  int64  `json:"unix"`
	Label string `json:"label,omitempty"`
}

// ApplicationLogSearchHints 是场景给应用日志检索的提示：最低级别、关键字白名单与锚点窗口半宽。
// 采集器保持场景无关，只按提示执行；为空则沿用整窗口取最新的旧行为。
type ApplicationLogSearchHints struct {
	MinSeverity         string   `json:"min_severity,omitempty"`
	Keywords            []string `json:"keywords,omitempty"`
	AnchorWindowSeconds int      `json:"anchor_window_seconds,omitempty"`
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
	// Anchors/Keywords/MinSeverity/AnchorWindowSeconds 来自场景提示（P0-5）；Anchors 为空时整窗口检索。
	Anchors             []ApplicationLogAnchor
	Keywords            []string
	MinSeverity         string
	AnchorWindowSeconds int
	// WorkloadScopes 是工作负载锚定检索范围（P1-4），来自 workload_resolution 证据；
	// 先于 service.name 精确候选发出，条目以 matched_workload 标注。
	WorkloadScopes []ApplicationLogWorkloadScope
}

const PostgresDBLogEvidenceSchemaV1 = "ai.postgres_db_log.v1"

// PostgresSlowLogEntry 是一条脱敏后的 RDS 慢日志统计记录。
// Count/Time/LockTime/Rows* 保留云上报告的原始字符串值：这些字段不是敏感数据，
// 且慢日志统计口径（时间单位等）以 RDS 返回为准，平台不臆造单位换算。
type PostgresSlowLogEntry struct {
	StartTime     string `json:"start_time,omitempty"`
	DatabaseName  string `json:"database_name,omitempty"`
	UserHash      string `json:"user_hash,omitempty"`
	ClientAddress string `json:"client_address,omitempty"`
	Type          string `json:"type,omitempty"`
	Count         string `json:"count,omitempty"`
	Time          string `json:"time,omitempty"`
	LockTime      string `json:"lock_time,omitempty"`
	RowsSent      string `json:"rows_sent,omitempty"`
	RowsExamined  string `json:"rows_examined,omitempty"`
	SQLOperation  string `json:"sql_operation,omitempty"`
	SQLHash       string `json:"sql_hash,omitempty"`
	SQLSummary    string `json:"sql_summary,omitempty"`
}

// PostgresErrorLogEntry 是一条脱敏后的 RDS 错误日志记录。
// ContentSummary 只保留首行脱敏摘要；DETAIL/CONTEXT 续行经脱敏后保留进 DetailSummary
// （死锁锁链、等待对象等关键诊断信息只在这里），STATEMENT/HINT 一律不落库，
// 只以 has_detail/has_statement 标记存在性，避免原文 SQL/业务参数进入证据。
// ErrorClass 是平台按固定规则对首行文本的确定性分类，不是模型推断。
type PostgresErrorLogEntry struct {
	Time string `json:"time,omitempty"`
	// Pid 是从日志行前缀/字段宽容解析出的后端进程号（无法解析时为 0，不臆造）。
	Pid            int32  `json:"pid,omitempty"`
	Level          string `json:"level,omitempty"`
	ErrorClass     string `json:"error_class,omitempty"`
	ContentSummary string `json:"content_summary,omitempty"`
	DetailSummary  string `json:"detail_summary,omitempty"`
	HasDetail      bool   `json:"has_detail,omitempty"`
	HasStatement   bool   `json:"has_statement,omitempty"`
}

// PostgresDBLogEvidenceResult 是 postgres_db_log 类型的独立证据快照，
// 由 RDS 慢日志/错误日志只读 API 直接采集（collection_source 固定），
// 与 postgres_activity 同窗同实例；慢日志与错误日志相互独立计数，
// 单侧失败记入 missing_evidence/collection_errors，不影响另一侧已采数据。
type PostgresDBLogEvidenceResult struct {
	Status             string                  `json:"status"`
	Reason             string                  `json:"reason,omitempty"`
	EvidenceID         string                  `json:"evidence_id,omitempty"`
	SchemaVersion      string                  `json:"schema_version,omitempty"`
	Provider           string                  `json:"provider,omitempty"`
	TraceID            string                  `json:"trace_id,omitempty"`
	ProjectID          string                  `json:"project_id,omitempty"`
	ResourceID         string                  `json:"resource_id,omitempty"`
	InstanceID         string                  `json:"instance_id,omitempty"`
	WindowStart        int64                   `json:"window_start,omitempty"`
	WindowEnd          int64                   `json:"window_end,omitempty"`
	CollectedAt        int64                   `json:"collected_at,omitempty"`
	OriginalCount      int                     `json:"original_count"`
	RetainedCount      int                     `json:"retained_count"`
	Truncated          bool                    `json:"truncated,omitempty"`
	SlowLogTotalCount  int32                   `json:"slow_log_total_count"`
	ErrorLogTotalCount int32                   `json:"error_log_total_count"`
	CollectionSource   string                  `json:"collection_source"`
	Limitations        []string                `json:"limitations,omitempty"`
	MissingEvidence    []string                `json:"missing_evidence,omitempty"`
	CollectionErrors   []string                `json:"collection_errors,omitempty"`
	SlowLogs           []PostgresSlowLogEntry  `json:"slow_logs,omitempty"`
	ErrorLogs          []PostgresErrorLogEntry `json:"error_logs,omitempty"`
	// 以下为 P0-3 增量字段（schema 保持 v1，均 omitempty 向后兼容）。
	// PullLimit 是每侧日志的有效分页拉取上限；ErrorLogCoveredStart/End 是已拉取错误日志实际覆盖的时间范围（Unix 秒）。
	PullLimit            int   `json:"pull_limit,omitempty"`
	ErrorLogCoveredStart int64 `json:"error_log_covered_start,omitempty"`
	ErrorLogCoveredEnd   int64 `json:"error_log_covered_end,omitempty"`
	// ErrorLogPIDParsed/Unparsed 统计已保留错误日志条目中 pid 解析成功/失败的数量，
	// 用于区分“窗口内无该 pid 的结束日志”与“日志格式无法解析 pid”。
	ErrorLogPIDParsed   int `json:"error_log_pid_parsed,omitempty"`
	ErrorLogPIDUnparsed int `json:"error_log_pid_unparsed,omitempty"`
	// SessionEndEvents 是为 Top 生命周期 pid 平台确定性派生的事务结束方式（定稿阶段计算）。
	SessionEndEvents []PostgresSessionEndEvent `json:"session_end_events,omitempty"`
}

// 会话结束方式分类（确定性规则，不是模型推断）。
const (
	SessionEndClientEOFOpenTx   = "client_eof_open_tx"
	SessionEndConnectionReset   = "connection_reset"
	SessionEndIdleInTxTimeout   = "idle_in_tx_timeout"
	SessionEndIdleSessionTO     = "idle_session_timeout"
	SessionEndAdminTerminate    = "admin_terminate"
	SessionEndDisconnection     = "disconnection"
	SessionEndUnknown           = "unknown"
	SessionEndSourceErrorLogPID = "error_log_pid"
)

// PostgresSessionEndEvent 是某个 Top pid 的事务/会话结束方式，来源是按 pid 关联的 RDS 错误日志。
// Summary 是已脱敏的首行摘要；SessionDurationSeconds 仅在存在 disconnection 日志（log_disconnections）时可得。
type PostgresSessionEndEvent struct {
	PID                    int32  `json:"pid"`
	EndClass               string `json:"end_class"`
	Time                   string `json:"time,omitempty"`
	Level                  string `json:"level,omitempty"`
	SessionDurationSeconds int64  `json:"session_duration_seconds,omitempty"`
	Summary                string `json:"summary,omitempty"`
	MatchedEntries         int    `json:"matched_entries,omitempty"`
	Source                 string `json:"source,omitempty"`
}
