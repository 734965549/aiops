package config

import "time"

// AI 上下文配置（批次 14A 自 config.go 拆分——规模纪律）；
// 装配、超时、预算与可选能力门控语义集中在 AIConfig 类型注释面。

// AIConfig 描述 AI 工具 provider 配置。
//
// 配置示例：
//
//	ai:
//	  providers:
//	    - id: demo-http-a
//	      name: Demo HTTP Provider A
//	      type: a
//	      base_url: http://127.0.0.1:9000
//	      api_key: <REPLACE_WITH_YOUR_API_KEY>  # 仅占位，禁止用于真实环境
//	      timeout_ms: 300000
//	      headers:
//	        X-Client-Name: aiops
//	      enabled: true
//	      description: 通用 HTTP API Key 工具提供方样例
//
// 环境变量示例：
//
//	AIOPS_AI__PROVIDERS 目前不做整段 JSON 反序列化，建议优先通过 YAML 维护 provider 列表。
//
// 启动时 cmd/api 会将 ai.providers 载入 toolgateway.ProviderRegistry 内存注册表；
// 纯 env 启动时可改用 POST /api/ai/providers API 维护。
type AIConfig struct {
	Providers             []AIProviderConfig `mapstructure:"providers"`
	OutboundAllowedHosts  []string           `mapstructure:"outbound_allowed_hosts"`
	OutboundAllowLoopback bool               `mapstructure:"outbound_allow_loopback"`
	// OutboundAllowPrivate 放行 RFC1918/ULA 私有地址出站（批次 G8）。
	// 仅供 compose 化 E2E 封闭网络使用，默认 false；生产严禁开启。
	OutboundAllowPrivate bool `mapstructure:"outbound_allow_private"`
	// EvidenceTimeoutMS 控制告警分析注入指标证据的取数预算（毫秒），0 使用默认 5000ms。
	EvidenceTimeoutMS int64 `mapstructure:"evidence_timeout_ms"`
	// EvidencePayloadMaxBytes 是单条定稿证据快照的字节上限，0 使用默认 32768。
	EvidencePayloadMaxBytes int `mapstructure:"evidence_payload_max_bytes"`
	// EvidenceRetentionDays 是证据 payload 保留天数，0 使用默认 180；到期仅清 payload，保留审计最小元数据。
	EvidenceRetentionDays int `mapstructure:"evidence_retention_days"`
	// EvidenceStorageBudgetBytes 是证据 payload 总存储预算，0 使用默认 5GiB；超预算按最旧优先清理。
	EvidenceStorageBudgetBytes int64 `mapstructure:"evidence_storage_budget_bytes"`
	// AnalysisOutputRetentionDays 是模型原始结构化输出与最终回答保留天数，0 使用默认 180。
	AnalysisOutputRetentionDays int `mapstructure:"analysis_output_retention_days"`
	// AnalysisOutputStorageBudgetBytes 是分析输出内容总存储预算，0 使用默认 1GiB。
	AnalysisOutputStorageBudgetBytes int64 `mapstructure:"analysis_output_storage_budget_bytes"`
	// AnalysisOutputMaxBytes 是单次分析 raw+final 内容上限，0 使用默认 64KiB。
	AnalysisOutputMaxBytes int `mapstructure:"analysis_output_max_bytes"`
	// RetentionCleanupIntervalS 是证据与分析输出留存清理 worker 的扫描间隔，0 使用默认 3600 秒。
	RetentionCleanupIntervalS int `mapstructure:"retention_cleanup_interval_s"`
	// PostgresEvidenceTimeoutMS 控制 RDS 历史会话/等待事件/Top SQL 与数据库日志的总预算，0 使用默认 15000ms。
	PostgresEvidenceTimeoutMS int64 `mapstructure:"postgres_evidence_timeout_ms"`
	// PostgresEvidenceRowLimit 控制 RDS 历史会话/等待事件/Top SQL 每类分页拉取的最大行数，0 使用默认 2000。
	PostgresEvidenceRowLimit int `mapstructure:"postgres_evidence_row_limit"`
	// PostgresDBLogRowLimit 控制 RDS 慢日志/错误日志每侧分页拉取的最大行数，0 使用默认 1000。
	PostgresDBLogRowLimit int `mapstructure:"postgres_db_log_row_limit"`
	// ApplicationLogEvidenceTimeoutMS 控制应用日志证据独立预算（含后端发现/授权/查询），0 使用默认 60000ms。
	ApplicationLogEvidenceTimeoutMS int64 `mapstructure:"application_log_evidence_timeout_ms"`
	// TraceEvidenceTimeoutMS 控制调用链证据独立预算（含实例坐标解析/后端发现/锚定查询/trace 扩展），0 使用默认 60000ms。
	TraceEvidenceTimeoutMS int64 `mapstructure:"trace_evidence_timeout_ms"`
	// TurnBudgetS 是单次对话（含 Agent Loop 多轮）的总时间预算，0 使用默认 600s。
	TurnBudgetS int `mapstructure:"turn_budget_s"`
	// EvidenceChainTimeoutS 是确定性取证链（告警→指标→资源→postgres 链→变更）的独立总预算（秒），
	// 0 使用默认 90s（证据完备性 P1-5，design §7.2）；超时由采集器如实降级为 limitation，
	// 不阻塞回答，也不侵蚀 Agent Loop 的 TurnBudgetS。
	EvidenceChainTimeoutS int `mapstructure:"evidence_chain_timeout_s"`
	// StreamIdleTimeoutS 是模型流式输出连续无新增量的最大等待时间（秒），
	// 0 使用默认 180s；低于 30s 按 30s 处理。SSE 注释/心跳行也会重置该计时。
	StreamIdleTimeoutS int `mapstructure:"stream_idle_timeout_s"`
	// ChatPromptTokenBudget 是 AI 助手单次请求（system + user prompt）的 token 预算，
	// 0 使用默认 32768；provider 配置了 context_window_tokens 时以模型窗口为准，本值仅作兜底。
	ChatPromptTokenBudget int `mapstructure:"chat_prompt_token_budget"`
	// ChatMaxOutputTokens 是单次模型输出上限（max_tokens）的全局默认，
	// 0 使用默认 4096；provider 配置了 max_output_tokens 时以 provider 为准。
	ChatMaxOutputTokens int `mapstructure:"chat_max_output_tokens"`
	// ServiceIdentityAutomationEnabled 控制 Slice 5 服务身份 AI 自动登记；nil 默认启用，显式 false 可紧急停用。
	ServiceIdentityAutomationEnabled *bool `mapstructure:"service_identity_automation_enabled"`
	// ServiceIdentityAutomationMinObservationCount 是自动判定前最小独立证据观测次数，0 使用默认 2。
	ServiceIdentityAutomationMinObservationCount int `mapstructure:"service_identity_automation_min_observation_count"`
	// ServiceIdentityAutomationMinConfidence 是双模型各自最低置信度，0 使用默认 0.8。
	ServiceIdentityAutomationMinConfidence float64 `mapstructure:"service_identity_automation_min_confidence"`
	// EmbeddingModel 批次 14A：嵌入模型名（OpenAI 兼容 /embeddings）——空串=禁用向量检索，
	// 记忆检索保持关键词路径。启用前提：类型 b provider 端点支持 embeddings 且
	// PostgreSQL 已安装 pgvector 扩展（缺失时自动降级关键词，迁移不阻塞）。
	EmbeddingModel string `mapstructure:"embedding_model"`
	// EmbeddingDimension 是嵌入向量维度，须与 EmbeddingModel 实际输出一致，
	// 0 使用默认 1536；维度错配时嵌入写失败降级（fail-soft），不阻塞记忆主链路。
	EmbeddingDimension int `mapstructure:"embedding_dimension"`
	// ProcessMetricsEnabled 控制批次 X6（W10b）进程级指标证据采集，默认关闭。
	// 仅华为 AGT.ECS agent 已配置进程监控的 ECS 实例有效；未经真实实例实测校准，
	// 启用前须阅读 ops/ai-contract.md §10.25.1 的语义陷阱（16 进程上限等）。
	ProcessMetricsEnabled *bool `mapstructure:"process_metrics_enabled"`
	// GapProbeEnabled 控制证据缺口周期探测 worker（证据完备性 P2-1），默认关闭；
	// 多实例部署只应在单实例启用（与既有可选 worker 口径一致）。
	GapProbeEnabled bool `mapstructure:"gap_probe_enabled"`
	// GapProbeIntervalS 是缺口探测 worker 扫描间隔（秒），0 使用默认 3600。
	GapProbeIntervalS int `mapstructure:"gap_probe_interval_s"`
	// PostgresDirectEnabled 控制只读直连证据采集（证据完备性 P2-2），默认关闭。
	// 安全敏感：启用前须阅读 ops/ai-contract.md §10.31 安全模型——固定模板只读、
	// 内核级只读事务、实例频率上限；仅在告警触发取证链执行，交互面不暴露。
	PostgresDirectEnabled bool `mapstructure:"postgres_direct_enabled"`
	// PostgresDirectMinIntervalS 是每实例直连采集频率下限（秒），0 使用默认 600（10 分钟）。
	// 只允许放宽不允许收紧到 60s 以下（保护生产库连接开销）。
	PostgresDirectMinIntervalS int `mapstructure:"postgres_direct_min_interval_s"`
	// ExecutionProposeEnabled 控制 Agent Loop 是否向模型开放 execution.tasks.propose（批次 L5h）；
	// nil 默认启用（用户决策开放），显式 false 为紧急停用开关——关闭后工具对模型不可见且不可达，
	// runbooks.list 只读目录不受影响。提议只会创建待人工确认的任务，见 ops/ai-contract.md §10.12.3。
	ExecutionProposeEnabled *bool `mapstructure:"execution_propose_enabled"`
}

// ExecutionProposeEnabledValue 返回提议工具开关；nil 默认启用。
func (c AIConfig) ExecutionProposeEnabledValue() bool {
	if c.ExecutionProposeEnabled == nil {
		return true
	}
	return *c.ExecutionProposeEnabled
}

// PostgresDirectMinInterval 每实例直连采集频率下限：默认 10 分钟，硬下限 60s。
func (c AIConfig) PostgresDirectMinInterval() int {
	if c.PostgresDirectMinIntervalS <= 0 {
		return 600
	}
	if c.PostgresDirectMinIntervalS < 60 {
		return 60
	}
	return c.PostgresDirectMinIntervalS
}

// ProcessMetricsEnabledValue 进程级指标证据门控：nil 默认关闭（与既有可选能力默认启用相反——
// 本能力未经真实实例校准，默认可用会违反"未实测前不臆造"纪律）。
func (c AIConfig) ProcessMetricsEnabledValue() bool {
	if c.ProcessMetricsEnabled == nil {
		return false
	}
	return *c.ProcessMetricsEnabled
}

// EmbeddingDimensionValue 嵌入维度：0/负值按 1536（OpenAI text-embedding-3 系默认）。
func (c AIConfig) EmbeddingDimensionValue() int {
	if c.EmbeddingDimension <= 0 {
		return 1536
	}
	return c.EmbeddingDimension
}

func (c AIConfig) ServiceIdentityAutomationEnabledValue() bool {
	if c.ServiceIdentityAutomationEnabled == nil {
		return true
	}
	return *c.ServiceIdentityAutomationEnabled
}

func (c AIConfig) ServiceIdentityAutomationMinObserved() int {
	if c.ServiceIdentityAutomationMinObservationCount <= 0 {
		return 2
	}
	return c.ServiceIdentityAutomationMinObservationCount
}

func (c AIConfig) ServiceIdentityAutomationConfidence() float64 {
	if c.ServiceIdentityAutomationMinConfidence <= 0 || c.ServiceIdentityAutomationMinConfidence > 1 {
		return 0.8
	}
	return c.ServiceIdentityAutomationMinConfidence
}

// EvidenceTimeout 返回指标证据取数预算。
func (c AIConfig) EvidenceTimeout() time.Duration {
	if c.EvidenceTimeoutMS <= 0 {
		return 5 * time.Second
	}
	return time.Duration(c.EvidenceTimeoutMS) * time.Millisecond
}

func (c AIConfig) EvidencePayloadLimit() int {
	if c.EvidencePayloadMaxBytes <= 0 {
		return 32 * 1024
	}
	return c.EvidencePayloadMaxBytes
}

// EvidencePayloadRetention 返回证据 payload 保留期。
func (c AIConfig) EvidencePayloadRetention() time.Duration {
	if c.EvidenceRetentionDays <= 0 {
		return 180 * 24 * time.Hour
	}
	return time.Duration(c.EvidenceRetentionDays) * 24 * time.Hour
}

// EvidenceStorageBudget 返回证据 payload 总存储预算。
func (c AIConfig) EvidenceStorageBudget() int64 {
	if c.EvidenceStorageBudgetBytes <= 0 {
		return 5 << 30
	}
	return c.EvidenceStorageBudgetBytes
}

// AnalysisOutputRetention 返回模型结构化输出与最终回答保留期。
func (c AIConfig) AnalysisOutputRetention() time.Duration {
	if c.AnalysisOutputRetentionDays <= 0 {
		return 180 * 24 * time.Hour
	}
	return time.Duration(c.AnalysisOutputRetentionDays) * 24 * time.Hour
}

// AnalysisOutputStorageBudget 返回分析输出内容总存储预算。
func (c AIConfig) AnalysisOutputStorageBudget() int64 {
	if c.AnalysisOutputStorageBudgetBytes <= 0 {
		return 1 << 30
	}
	return c.AnalysisOutputStorageBudgetBytes
}

// AnalysisOutputLimit 返回单次分析 raw+final 内容上限。
func (c AIConfig) AnalysisOutputLimit() int {
	if c.AnalysisOutputMaxBytes <= 0 {
		return 64 * 1024
	}
	return c.AnalysisOutputMaxBytes
}

// GapProbeInterval 返回缺口探测 worker 扫描间隔。
func (c AIConfig) GapProbeInterval() time.Duration {
	if c.GapProbeIntervalS <= 0 {
		return time.Hour
	}
	return time.Duration(c.GapProbeIntervalS) * time.Second
}

// RetentionCleanupInterval 返回留存治理 worker 扫描间隔。
func (c AIConfig) RetentionCleanupInterval() time.Duration {
	if c.RetentionCleanupIntervalS <= 0 {
		return time.Hour
	}
	return time.Duration(c.RetentionCleanupIntervalS) * time.Second
}

func (c AIConfig) PostgresEvidenceTimeout() time.Duration {
	if c.PostgresEvidenceTimeoutMS <= 0 {
		return 15 * time.Second
	}
	return time.Duration(c.PostgresEvidenceTimeoutMS) * time.Millisecond
}

// PostgresEvidenceRowsLimit 返回 RDS 历史会话/等待事件/Top SQL 每类分页拉取行数上限。
func (c AIConfig) PostgresEvidenceRowsLimit() int {
	if c.PostgresEvidenceRowLimit <= 0 {
		return 2000
	}
	return c.PostgresEvidenceRowLimit
}

// PostgresDBLogRowsLimit 返回 RDS 慢日志/错误日志每侧分页拉取行数上限。
func (c AIConfig) PostgresDBLogRowsLimit() int {
	if c.PostgresDBLogRowLimit <= 0 {
		return 1000
	}
	return c.PostgresDBLogRowLimit
}

// ApplicationLogEvidenceTimeout 返回应用日志证据链的独立超时；它与 RDS 历史会话预算分离，
// 避免 SigNoz 等日志后端 14-20s 的真实查询被 RDS 查询剩余预算挤占。
func (c AIConfig) ApplicationLogEvidenceTimeout() time.Duration {
	if c.ApplicationLogEvidenceTimeoutMS <= 0 {
		return 60 * time.Second
	}
	return time.Duration(c.ApplicationLogEvidenceTimeoutMS) * time.Millisecond
}

// TraceEvidenceTimeout 返回调用链证据链的独立超时；锚点窗口×服务候选的查询放大与
// trace 扩展查询需要独立预算，不与 RDS 历史会话或应用日志相互挤占。
func (c AIConfig) TraceEvidenceTimeout() time.Duration {
	if c.TraceEvidenceTimeoutMS <= 0 {
		return 60 * time.Second
	}
	return time.Duration(c.TraceEvidenceTimeoutMS) * time.Millisecond
}

// TurnBudgetTimeout 返回单次对话总时间预算。
func (c AIConfig) TurnBudgetTimeout() time.Duration {
	if c.TurnBudgetS <= 0 {
		return 10 * time.Minute
	}
	return time.Duration(c.TurnBudgetS) * time.Second
}

// EvidenceChainTimeout 返回确定性取证链独立预算，默认 90 秒（证据完备性 P1-5）。
func (c AIConfig) EvidenceChainTimeout() time.Duration {
	if c.EvidenceChainTimeoutS <= 0 {
		return 90 * time.Second
	}
	return time.Duration(c.EvidenceChainTimeoutS) * time.Second
}

// ChatPromptTokenBudgetLimit 返回 AI 助手单次 prompt 的全局 token 预算。
func (c AIConfig) ChatPromptTokenBudgetLimit() int {
	if c.ChatPromptTokenBudget <= 0 {
		return 32 * 1024
	}
	return c.ChatPromptTokenBudget
}

// ChatMaxOutputTokensLimit 返回单次模型输出上限的全局默认。
func (c AIConfig) ChatMaxOutputTokensLimit() int {
	if c.ChatMaxOutputTokens <= 0 {
		return 4 * 1024
	}
	return c.ChatMaxOutputTokens
}

// StreamIdleTimeout 返回模型流式输出空闲超时。
func (c AIConfig) StreamIdleTimeout() time.Duration {
	if c.StreamIdleTimeoutS <= 0 {
		return 180 * time.Second
	}
	if c.StreamIdleTimeoutS < 30 {
		return 30 * time.Second
	}
	return time.Duration(c.StreamIdleTimeoutS) * time.Second
}
