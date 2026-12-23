package application

import (
	"context"
	"time"

	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	"github.com/734965549/aiops/pkg/metricstats"
)

// ApplicationCatalogPort 校验巡检策略 scope.application_ids 是否存在于资产注册表，
// 并解析应用的已验证观测服务名（证据范围真实化依赖）。
type ApplicationCatalogPort interface {
	ExistsByID(ctx context.Context, applicationID string) (bool, error)
	GetByID(ctx context.Context, applicationID string) (*ApplicationInfo, error)
}

// ApplicationInfo 巡检证据范围解析所需的应用视图。
// ObservabilityServiceNames 只含 CMDB 已验证别名层（人工作证或第二证据
// corroborate）；未验证层不得用于证据采集（asset 域契约）。
type ApplicationInfo struct {
	ApplicationID             string
	Name                      string
	ObservabilityServiceNames []string
}

// ApplicationResourceView 巡检指标维度解析所需的最小资源视图（批次 N7）。
type ApplicationResourceView struct {
	ResourceID      string
	CloudResourceID string
	ResourceType    string
}

// ResourceCatalogPort 按应用列出 CMDB 资源，供 metrics 证据 dimensions 真实化。
// 只读已登记资源；无 cloud_resource_id 的资源不参与维度构造（无法定位云侧实体）。
type ResourceCatalogPort interface {
	ListResources(ctx context.Context, applicationID string) ([]ApplicationResourceView, error)
}

// AccountScopePort 解析集成账号的巡检范围默认值（证据范围真实化依赖）。
type AccountScopePort interface {
	// DefaultRegion 返回账号登记的首个 region；无登记时返回空串，由调用方
	// 按 provider 语义处理（不得由巡检层臆造默认值）。
	DefaultRegion(ctx context.Context, accountID string) (string, error)
}

// TopologyEdgeView 巡检发现拓扑上下文的一条边（端点类型/名称已解析）。
type TopologyEdgeView struct {
	SourceType   string
	SourceName   string
	RelationType string
	TargetType   string
	TargetName   string
	// Origin/TrustLevel 保留边来源与可信度（CMDB T1+ 过滤与 Prompt 措辞依赖）。
	Origin     string
	TrustLevel string
}

// ResourceTopologyPort 解析应用相关的 CMDB 拓扑边（cloud_sync/ai_weave/manual
// 等 T1+ 边；T0 假设边不进入巡检证据）。只读已物化边，不触发派生计算。
type ResourceTopologyPort interface {
	CloudTopologyEdges(ctx context.Context, applicationID string) ([]TopologyEdgeView, error)
}

// ServiceResolutionQuery 巡检服务目标解析输入：按应用锚点汇总服务候选。
type ServiceResolutionQuery struct {
	ApplicationIDs []string
}

// ServiceCandidate 是一个可用于只读 trace/log 查询的观测服务候选。
type ServiceCandidate struct {
	Name          string
	Source        string
	TrustLevel    string
	ApplicationID string
}

// ServiceResolutionPort 解析应用的观测服务候选（CMDB 已验证别名 + 应用名
// 回退），供巡检 traces/logs 检查在别名层为空时仍能定位服务；候选只用于
// 只读取证查询，证据中保留来源与可信级别。
type ServiceResolutionPort interface {
	ResolveServiceCandidates(ctx context.Context, q ServiceResolutionQuery) ([]ServiceCandidate, error)
}

// ChangeEvidenceItem 是巡检上下文中的一条近期变更（脱敏摘要）。
type ChangeEvidenceItem struct {
	ChangeID    string
	Title       string
	ChangeType  string
	RiskLevel   string
	Status      string
	ScheduledAt int64
	FinishedAt  int64
}

// ChangeEvidencePort 读取应用在窗口内的近期变更记录（只读）。
type ChangeEvidencePort interface {
	RecentChanges(ctx context.Context, applicationID string, from, to int64) ([]ChangeEvidenceItem, error)
}

// ObservabilityQueryPort 巡检证据采集所需的 Observability 查询端口。
type ObservabilityQueryPort interface {
	QueryMetrics(ctx context.Context, actor obsapp.Actor, q obsdomain.MetricQuery) (*obsapp.MetricQueryResult, error)
	SearchLogs(ctx context.Context, actor obsapp.Actor, q obsdomain.LogQuery) (*obsapp.LogSearchResult, error)
	QueryTraces(ctx context.Context, actor obsapp.Actor, q obsdomain.TraceQuery) (*obsapp.TraceQueryResult, error)
	QueryTopology(ctx context.Context, actor obsapp.Actor, q obsdomain.TopologyQuery) (*obsapp.TopologyQueryResult, error)
}

// CheckEvidenceInput 单次检查项证据采集输入。
type CheckEvidenceInput struct {
	Check     string
	AccountID string
	Provider  string
	Region    string
	Service   string
	// Namespace/Dimensions 批次 N7：metrics 证据按 CMDB 资源真实维度采集；
	// Dimensions 为空时分析器不得静默回退 namespace 级聚合（由 run 编排层
	// 决定诚实缺失语义）。Namespace 缺省 SYS.ECS 保持兼容。
	Namespace  string
	Dimensions map[string]string
	// DimensionTarget 维度归因标签（timeline/分析归因用，如 cloud_resource_id）。
	DimensionTarget string
	From            int64
	To              int64
}

// EvidenceSummary 证据摘要（脱敏后供分析与审计）。
type EvidenceSummary struct {
	// DimensionTarget 批次 N7：metrics 证据的维度归因（cloud_resource_id）；
	// 非维度证据保持空串。
	DimensionTarget string
	Check           string
	Type            string
	EvidenceID      string
	// Service 是证据归因的观测服务名（traces/logs 类证据）；空表示证据
	// 无服务维度（如 namespace 级指标），分析不得为其臆造服务归因。
	Service    string
	Metric     string
	Unit       string
	MaxValue   float64
	SpanCount  int
	ErrorSpans int
	EntryCount int
	// Stats 是时序统计（趋势/基线/越限/容量预测）；仅 metrics 证据填充。
	Stats *metricstats.Stats
	// Series 是脱敏降采样曲线点（最多 168 点），供 Prompt 与前端曲线展示。
	Series []metricstats.Point
	// Threshold/Operator 是本次检查使用的阈值口径（供前端阈值带与规则说明）。
	Threshold float64
	Operator  string
	// Context 是拓扑/变更等非时序证据的可读上下文（脱敏、限长）。
	Context string
}

// AffectedResourceDTO 受影响资源摘要。
type AffectedResourceDTO struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// RecommendationDraft 分析阶段建议草稿。
type RecommendationDraft struct {
	Title              string
	Reason             string
	SuggestedAction    string
	RiskLevel          string
	CanCreateExecution bool
	Confidence         float64
	Uncertainty        string
	// 结构化解决方案字段。
	Steps          []string
	Impact         string
	Verification   string
	Rollback       string
	ExpectedEffect string
}

// AnalysisResult 规则/Agent 分析输出。
type AnalysisResult struct {
	Category          string
	RiskLevel         string
	Summary           string
	Detail            string
	AffectedResources []AffectedResourceDTO
	EvidenceRefs      []string
	Confidence        float64
	Uncertainty       string
	Recommendations   []RecommendationDraft
}

// Analyzer 证据采集与分析端口。
type Analyzer interface {
	CollectEvidence(ctx context.Context, actor Actor, input CheckEvidenceInput) (*EvidenceSummary, error)
	Analyze(ctx context.Context, checks []string, evidence []EvidenceSummary) (*AnalysisOutcome, error)
}

// ContextEvidenceInput 是巡检上下文证据（调用拓扑等）的采集输入。
type ContextEvidenceInput struct {
	AccountID      string
	Provider       string
	Region         string
	ApplicationIDs []string
	From           int64
	To             int64
}

// ContextEvidenceCollector 是可选的上下文证据采集端口：由 EvidenceAnalyzer
// 实现调用拓扑采集，AIAnalyzer 负责委托；不实现时跳过上下文采集。
type ContextEvidenceCollector interface {
	CollectContextEvidence(ctx context.Context, actor Actor, input ContextEvidenceInput) ([]EvidenceSummary, error)
}

// CreateAgentTaskRequest 从建议创建 agent 模式执行任务。
type CreateAgentTaskRequest struct {
	Name          string
	SourceID      string
	MediumID      string
	CommandSpecID string
	Arguments     map[string]any
	RiskLevel     string
	Environment   string
	TargetType    string
	TargetID      string
	TargetName    string
}

// CreateAgentTaskResult 创建结果摘要。
type CreateAgentTaskResult struct {
	TaskID    string
	Status    string
	RiskLevel string
}

// ExecutionCreatorPort 创建 Execution Task，不直接执行。
type ExecutionCreatorPort interface {
	CreateAgentTask(ctx context.Context, actor Actor, req CreateAgentTaskRequest) (*CreateAgentTaskResult, error)
}

// RecommendationReferencePort 校验建议关联的 Runbook 模板 / 知识库文档是否存在。
// 装配层用 runbook/knowledge 用例层适配（巡检不反向 import 对方上下文实现）。
type RecommendationReferencePort interface {
	RunbookTemplateExists(ctx context.Context, templateID string) (bool, error)
	KnowledgeDocumentExists(ctx context.Context, documentID string) (bool, error)
}

// KnowledgeEffectFeedbackPort 把建议效果验证回写到关联知识文档（有效/无效计数）。
// 失败仅告警不阻断建议效果记录（best-effort）。
type KnowledgeEffectFeedbackPort interface {
	RecordKnowledgeEffectFeedback(ctx context.Context, actor Actor, documentID string, useful bool) error
}

func defaultTimeWindow() (int64, int64) {
	to := time.Now().Unix()
	return to - 3600, to
}
