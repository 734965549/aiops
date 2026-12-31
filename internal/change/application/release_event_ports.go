package application

import (
	"context"
	"time"

	"github.com/734965549/aiops/internal/change/domain"
)

// 发版事件端口与跨上下文快照 DTO（步骤 12.2）。
// 采集器只通过本文件定义的端口与外部交互；CCE 读取由装配层适配注入，change 不 import observability 基础设施。

// ReleaseEventFilter 发版事件列表过滤。
type ReleaseEventFilter struct {
	ServiceName   string
	Environment   string
	ClusterID     string
	Namespace     string
	WorkloadKind  string
	WorkloadName  string
	ApplicationID string
	Kind          string
	Status        string
	Origin        string
	StartedFrom   *time.Time
	StartedTo     *time.Time
	Offset        int
	Limit         int
}

// ReleaseSyncFreshness 采集最近成功/失败状态（页面与 AI 据此判断数据是否过期）。
type ReleaseSyncFreshness struct {
	LastSuccessAt *time.Time
	LastError     string
	UpdatedAt     time.Time
}

// ReleaseEventListResult 列表结果与数据新鲜度。
type ReleaseEventListResult struct {
	Items         []domain.ReleaseEvent
	Total         int64
	LastSuccessAt *time.Time
	Stale         bool
}

// ReleaseEventRepository 发版事件持久化端口。
type ReleaseEventRepository interface {
	// CreateManual 手工补录；source_id+external_id 或 event_id 冲突返回 domain.ErrReleaseEventExists。
	CreateManual(ctx context.Context, event *domain.ReleaseEvent) error
	// UpsertDetected 按 source_id+external_id 幂等写入采集事件；已存在时仅按状态前进规则更新状态与 finished_at。
	UpsertDetected(ctx context.Context, event *domain.ReleaseEvent) (created bool, err error)
	// AdvanceStatus 只对已存在事件推进状态（running -> success/failed/canceled）；不存在时 updated=false 且不报错。
	AdvanceStatus(ctx context.Context, sourceID, externalID string, status domain.ReleaseStatus, finishedAt *time.Time, at time.Time) (updated bool, err error)
	List(ctx context.Context, filter ReleaseEventFilter) ([]domain.ReleaseEvent, int64, error)
	// UpdateEnrichment 只补充空白的 operator_name/commit_id/change_url（步骤 12.3：CodeArts 补全）；
	// 不改时间、镜像、状态等事实字段；返回是否有行被更新。
	UpdateEnrichment(ctx context.Context, eventID, operatorName, commitID, changeURL string, at time.Time) (updated bool, err error)
}

// CodeArtsPipelineRun 是 CodeArts 流水线运行记录的只读摘要（步骤 12.3）。
// 安全边界：不保存提交说明、代码仓地址和构建参数。
type CodeArtsPipelineRun struct {
	PipelineID   string
	PipelineName string
	RunID        string
	Status       string
	OperatorName string
	CommitID     string
	ChangeURL    string
	StartTime    *time.Time
	EndTime      *time.Time
	// ImageTags 是流水线产物镜像标签（拿不到时为空，走服务名+10 分钟内时间窗回退匹配）。
	ImageTags []string
}

// CodeArtsPipelineSource 由装配层适配 CodeArts Pipeline 只读接口（步骤 12.3）。
type CodeArtsPipelineSource interface {
	ListPipelineRuns(ctx context.Context, from, to time.Time, serviceNames []string) ([]CodeArtsPipelineRun, error)
}

// ReleaseWorkloadStateRepository 当前生效工作负载状态持久化端口。
type ReleaseWorkloadStateRepository interface {
	ListByCluster(ctx context.Context, accountID, region, cloudClusterID string) ([]domain.ReleaseWorkloadState, error)
	UpsertStates(ctx context.Context, states []domain.ReleaseWorkloadState) error
}

// ReleaseSyncLeaseStore 采集租约与新鲜度存储端口（对齐 alert_source_sync_lease 语义）。
type ReleaseSyncLeaseStore interface {
	Acquire(ctx context.Context, sourceID, ownerID string, ttl time.Duration) (bool, error)
	Renew(ctx context.Context, sourceID, ownerID string, ttl time.Duration) (bool, error)
	Release(ctx context.Context, sourceID, ownerID string) error
	// MarkResult 仅当租约仍由 ownerID 持有时更新 last_success_at/last_error，防旧 worker 覆盖。
	MarkResult(ctx context.Context, sourceID, ownerID string, at time.Time, success bool, detail string) (bool, error)
	Freshness(ctx context.Context, sourceID string) (*ReleaseSyncFreshness, error)
}

// ReleaseEventTarget 一次 CCE 集群观测目标。
type ReleaseEventTarget struct {
	AccountID         string
	Provider          string
	Region            string
	ClusterResourceID string // CMDB 中 CCE 集群资源业务 ID
	CloudClusterID    string
}

// ReleaseClusterSnapshot 一次 CCE 集群只读快照（仅名称/镜像/摘要/状态/时间，不含环境变量/Secret）。
type ReleaseClusterSnapshot struct {
	ReplicaSets []ObservedReplicaSet
	Workloads   []ObservedWorkload
}

// ObservedReplicaSet ReplicaSet 最小视图。
type ObservedReplicaSet struct {
	Namespace   string
	Name        string
	Deployment  string
	Revision    string
	CreatedAt   time.Time
	Desired     int32
	Ready       int32
	Images      []string
	RestartedAt string
}

// ObservedWorkload Deployment/StatefulSet/DaemonSet 最小视图。
type ObservedWorkload struct {
	Kind         string // Deployment / StatefulSet / DaemonSet
	Namespace    string
	Name         string
	Images       []string
	ImageDigests []string // 运行中 Pod 的实际镜像摘要（固定标签版本变化识别）
	Desired      int32
	Ready        int32
	FailedReason string
	RestartedAt  string
	CreatedAt    time.Time
}

// ReleaseEventSource CCE 读取与目标发现端口（装配层适配账号/CMDB/CCE 客户端）。
type ReleaseEventSource interface {
	ListTargets(ctx context.Context) ([]ReleaseEventTarget, error)
	FetchSnapshot(ctx context.Context, target ReleaseEventTarget) (*ReleaseClusterSnapshot, error)
}

// ObservedWorkloadService 待自动登记为服务的工作负载（CCE 观测事实）。
type ObservedWorkloadService struct {
	AccountID         string
	Provider          string
	Region            string
	ClusterResourceID string
	CloudClusterID    string
	Namespace         string
	WorkloadKind      string
	WorkloadName      string
}

// WorkloadServiceRegistrar 工作负载自动登记为服务端口（asset 上下文适配注入）。
type WorkloadServiceRegistrar interface {
	EnsureWorkloadServices(ctx context.Context, workloads []ObservedWorkloadService) error
}
