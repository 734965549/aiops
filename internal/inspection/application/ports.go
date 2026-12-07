package application

import (
	"context"
	"time"

	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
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
}

// ResourceTopologyPort 解析应用宿主资源的 cloud_sync 派生拓扑边
//（3.6d：拓扑上下文进巡检证据链；只读派生边，不触发新的派生计算）。
type ResourceTopologyPort interface {
	CloudTopologyEdges(ctx context.Context, applicationID string) ([]TopologyEdgeView, error)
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
	From      int64
	To        int64
}

// EvidenceSummary 证据摘要（脱敏后供分析与审计）。
type EvidenceSummary struct {
	Check      string
	Type       string
	EvidenceID string
	// Service 是证据归因的观测服务名（traces/logs 类证据）；空表示证据
	// 无服务维度（如 namespace 级指标），分析不得为其臆造服务归因。
	Service    string
	Metric     string
	MaxValue   float64
	SpanCount  int
	ErrorSpans int
	EntryCount int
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

func defaultTimeWindow() (int64, int64) {
	to := time.Now().Unix()
	return to - 3600, to
}
