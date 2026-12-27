package domain

import (
	"context"
	"time"
)

// 仓储接口定义在 domain 层，由 infrastructure/persistence 用 GORM 实现（DDD 依赖倒置）。
// 表结构与索引建议见 ops/alert-contract.md §7.3、§11。

// AlertFilter 告警列表筛选条件，由 application 层从 HTTP §8.1 查询参数组装。
type AlertFilter struct {
	Statuses       []AlertStatus
	Severities     []AlertSeverity
	Source         string
	SourceID       string
	BusinessLine   string
	Environment    string
	ApplicationID  string
	ResourceID     string
	// ResourceRefs 非空时按资源引用匹配：resource_id 或 labels 中的 cloud_resource_id /
	// rds_cluster_id / instance_id 任一命中。供 AI 资源告警历史按 CMDB ID/云 ID 兼容匹配。
	ResourceRefs   []string
	AssigneeUserID string
	Keyword        string // 搜索 name / summary / resource_name
	ActiveOnly     bool   // 仅未关闭
	FromFirstSeen  *time.Time
	ToFirstSeen    *time.Time
	// OwnerTeams 数据范围过滤（批次 2）：非空时仅返回归属账号 owner_team 在集合内的告警。
	// 归属派生链：labels.account_id 直连优先，resource_id 经 asset_resource 归属账号兜底；
	// 两条链都无归属信息的告警不匹配（严格语义）。空切片表示不过滤——调用方在严格语义下
	// 应自行短路为空结果，而不是把空集合传进来（避免语义歧义）。
	OwnerTeams []string
	Limit      int
	Offset     int
}

// AssetBackfillLink 是一次历史告警归属持久化回填要写入的字段（空字段不写）。
type AssetBackfillLink struct {
	AlertID         string
	ApplicationID   string
	ApplicationName string
	ResourceID      string
	ResourceName    string
}

// AlertRepository 告警主记录持久化接口。
type AlertRepository interface {
	Create(ctx context.Context, alert *Alert) error
	Update(ctx context.Context, alert *Alert) error
	GetByID(ctx context.Context, alertID string) (*Alert, error)
	// FindActiveByDedupKey 查找同一接入源下未 closed 的 active 告警（用于去重更新）。
	FindActiveByDedupKey(ctx context.Context, sourceID, dedupKey string) (*Alert, error)
	// FindLatestByDedupKey 查找同一接入源下 dedup_key 的最新生命周期记录（含 closed），
	// 供拉取式接入判断 record_id 是否已恢复/关闭，避免旧 firing 重开。
	FindLatestByDedupKey(ctx context.Context, sourceID, dedupKey string) (*Alert, error)
	// MaxLifecycleSeq 返回 dedup_key 下已有最大 lifecycle_seq，closed 后重开时 +1。
	MaxLifecycleSeq(ctx context.Context, dedupKey string) (int, error)
	List(ctx context.Context, filter AlertFilter) ([]Alert, error)
	// ListExpiredSilenced 列出静默已到期的告警（status=silenced 且 silenced_until < now），
	// 供到期自动恢复 worker 使用（W4c）。
	ListExpiredSilenced(ctx context.Context, now time.Time, limit int) ([]Alert, error)
	Count(ctx context.Context, filter AlertFilter) (int64, error)
	// VisibleInOwnerTeams 判定单条告警在 owner_team 集合内是否可见（批次 Z4a 详情对象级收窄）。
	// 归属派生链与列表过滤完全同构（labels.account_id 直连 + resource_id 兜底）；
	// ownerTeams 为空时返回 false（严格语义——调用方不得把空集合当不过滤）。
	VisibleInOwnerTeams(ctx context.Context, alertID string, ownerTeams []string) (bool, error)
}

// AlertEventRepository 告警时间线持久化接口。
type AlertEventRepository interface {
	Create(ctx context.Context, event *AlertEvent) error
	ListByAlertID(ctx context.Context, alertID string) ([]AlertEvent, error)
	// ListRecentByAlertID 返回最近 limit 条事件（仍按时间升序），
	// 供详情与"最新事件"读取使用，避免高频重复触发告警的时间线全量加载。
	ListRecentByAlertID(ctx context.Context, alertID string, limit int) ([]AlertEvent, error)
	CountByAlertID(ctx context.Context, alertID string) (int64, error)
}

// AlertSourceRepository 接入源持久化接口。
type AlertSourceRepository interface {
	Create(ctx context.Context, source *AlertSource) error
	Update(ctx context.Context, source *AlertSource) error
	GetByID(ctx context.Context, sourceID string) (*AlertSource, error)
	List(ctx context.Context) ([]AlertSource, error)
	Delete(ctx context.Context, sourceID string) error
}

// AlertSilenceRepository 静默记录持久化接口。
type AlertSilenceRepository interface {
	Create(ctx context.Context, silence *AlertSilence) error
}
