package application

import "context"

// 批次 W10a：变更源证据采集端口——解除 generic 场景 EvidencePlan 中
// recent_changes"变更源未接入"恒缺失（adr-ai-diagnosis-engine-v2 缺失证据治理）。
// 变更记录是诊断"变更引入问题"假设的一手证据：告警前窗口内的发布/回滚/变更动作
// 与故障时间相关性是运维排查的标准路径。

// RecentChangesQuery 变更证据查询：应用/资源/环境维度 + 告警中心时间窗（步骤 13）。
type RecentChangesQuery struct {
	ApplicationID string
	ResourceID    string
	Environment   string
	WindowStart   int64 // Unix 秒
	WindowEnd     int64
	Limit         int
}

// 变更证据关联分级（步骤 13，ops/ai-contract.md §10.26）。
const (
	ChangeAssociationSameApplication = "same_application"
	ChangeAssociationSameResource    = "same_resource"
	ChangeAssociationDependency      = "dependency"
	ChangeAssociationTimeOnly        = "time_only"
	ChangeSourceChangeOrder          = "change_order"
	ChangeSourceReleaseEvent         = "release_event"
)

// RecentChangeItem 单条变更证据项——诊断只读视图，不含发布计划/报告正文（prompt 体积控制）。
type RecentChangeItem struct {
	EventID     string `json:"event_id,omitempty"`
	ChangeID    string `json:"change_id"`
	Title       string `json:"title"`
	ChangeType  string `json:"change_type"`
	RiskLevel   string `json:"risk_level"`
	Status      string `json:"status"`
	Version     string `json:"version,omitempty"`
	ScheduledAt int64  `json:"scheduled_at,omitempty"`
	FinishedAt  int64  `json:"finished_at,omitempty"`
	// 步骤 13：来源、关联分级与发版事件字段。
	Source                 string   `json:"source,omitempty"`
	Association            string   `json:"association,omitempty"`
	ServiceName            string   `json:"service_name,omitempty"`
	Environment            string   `json:"environment,omitempty"`
	Kind                   string   `json:"kind,omitempty"`
	OperatorName           string   `json:"operator_name,omitempty"`
	RelatedApplicationID   string   `json:"related_application_id,omitempty"`
	RelatedApplicationName string   `json:"related_application_name,omitempty"`
	ImagesBefore           []string `json:"images_before,omitempty"`
	ImagesAfter            []string `json:"images_after,omitempty"`
	StartedAt              int64    `json:"started_at,omitempty"`
}

// RecentChangesResult 变更证据结果——状态语义与其他证据一致：
// ok/skipped/error/permission_denied；reason 给出来源缺失或降级原因。
type RecentChangesResult struct {
	Status               string             `json:"status"`
	Reason               string             `json:"reason,omitempty"`
	EvidenceID           string             `json:"evidence_id,omitempty"`
	ApplicationID        string             `json:"application_id"`
	WindowStart          int64              `json:"window_start"`
	WindowEnd            int64              `json:"window_end"`
	CollectedAt          int64              `json:"collected_at"`
	Items                []RecentChangeItem `json:"items"`
	Truncated            bool               `json:"truncated"`
	ReleaseStale         bool               `json:"release_stale,omitempty"`
	ReleaseLastSuccessAt int64              `json:"release_last_success_at,omitempty"`
	Notes                []string           `json:"notes,omitempty"`
}

// RecentChangesPort 由 infrastructure/change 适配变更模块实现。
type RecentChangesPort interface {
	CollectRecentChanges(ctx context.Context, userID string, q RecentChangesQuery) (*RecentChangesResult, error)
}

// RecentChangesContext 是告警应用/资源的关联上下文（步骤 13）。
type RecentChangesContext struct {
	ApplicationID           string
	ApplicationName         string
	Environment             string
	ResourceID              string
	ResourceName            string
	RelatedApplicationIDs   []string
	RelatedApplicationNames map[string]string
}

// RecentChangesContextResolver 由 AI asset 适配器实现：解析告警应用/资源及上下游应用集合。
type RecentChangesContextResolver interface {
	ResolveRecentChangesContext(ctx context.Context, applicationID, resourceID string) (*RecentChangesContext, error)
}

// RecentChangesReleaseService 是发版服务名解析到 CMDB 服务资源的结果（步骤 13）。
type RecentChangesReleaseService struct {
	ResourceID      string
	ApplicationID   string
	ApplicationName string
}

// RecentChangesReleaseResolver 由 AI asset 适配器实现：发版服务名 → 工作负载资源/应用，
// 以及服务资源是否依赖告警资源（dependency 关联判定）。
type RecentChangesReleaseResolver interface {
	ResolveReleaseService(ctx context.Context, serviceName, namespace, clusterID string) (*RecentChangesReleaseService, error)
	ReleaseDependsOnResource(ctx context.Context, serviceResourceID, targetResourceID string) (bool, error)
}

// ChangeScopeRef 是变更/发版条目的数据范围属性（步骤 13：逐条过滤）。
type ChangeScopeRef struct {
	OwnerID string
	Tags    []string
}

// ChangeScopeAuthorizer 由 AI identity 适配器实现：按用户数据范围判定变更条目可见性。
type ChangeScopeAuthorizer interface {
	AuthorizeChangeScope(ctx context.Context, userID string, ref ChangeScopeRef) (bool, error)
}
