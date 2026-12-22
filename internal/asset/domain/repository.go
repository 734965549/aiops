package domain

import (
	"context"
	"time"
)

// ResourceMatchQuery 资源匹配查询条件（ops/alert-contract.md §9.1：namespace/pod/node/instance/resource_name）。
type ResourceMatchQuery struct {
	ApplicationID string
	Name          string
	ResourceType  string
	Namespace     string
	Pod           string
	Node          string
	Instance      string
}

// ApplicationFilter 应用注册表列表分页过滤（对应 ops/cloud-observability-contract.md §5.5 标准分页查询）。
type ApplicationFilter struct {
	// BusinessLine/Environment/Cluster 全局维度过滤（adr-global-context-switcher）：
	// 精确匹配应用锚点字段；空不下发。Environment 同时是应用事实标准字段。
	BusinessLine string
	Environment  string
	Cluster      string
	Limit        int
	Offset       int
}

// ApplicationRepository 应用注册表持久化接口。
type ApplicationRepository interface {
	Create(ctx context.Context, app *Application) error
	List(ctx context.Context) ([]Application, error)
	// ListPaged 按分页过滤返回应用列表与总数（page 从 1 开始，由调用方换算 Offset）。
	ListPaged(ctx context.Context, filter ApplicationFilter) ([]Application, int64, error)
	GetByID(ctx context.Context, id string) (*Application, error)
	Update(ctx context.Context, app *Application) error
	Delete(ctx context.Context, id string) error
	FindByNameEnv(ctx context.Context, name, environment string) (*Application, error)
	// SearchByKeyword 按名称/描述模糊检索应用（批次 J5a，AI assets.get）。
	// 确定性排序 name ASC, id ASC；limit 由调用方截断，实现不返回多于 limit 条。
	SearchByKeyword(ctx context.Context, keyword string, limit int) ([]Application, error)
	ExistsByID(ctx context.Context, id string) (bool, error)
	Count(ctx context.Context) (int64, error)
}

// ResourceFilter 资源注册表列表分页过滤（对应 ops/cloud-observability-contract.md §5.5.4）。
// Keyword 为跨字段模糊匹配，Source 为精确匹配；SortBy/SortOrder 由持久层按白名单校验，
// 非法值一律回退到 created_at ASC, id ASC，避免把外部输入拼进 ORDER BY。
type ResourceFilter struct {
	CloudResourceType string
	Region            string
	SyncStatus        string
	Keyword           string
	Source            string
	SortBy            string
	SortOrder         string
	Limit             int
	Offset            int
}

// ResourceFilterOptions 资源注册表筛选字典：只统计当前应用下实际出现的非空值。
type ResourceFilterOptions struct {
	CloudResourceTypes []string
	Regions            []string
}

// CloudResourceFilter 云同步资源发现过滤（AI resources.list）。
// IntegrationAccountID 必填；OwnerTeams 非空时仅返回账号 owner_team 在集合内的资源，
// 通过子查询 integration_account 过滤，不在 asset 层 join 模型。
type CloudResourceFilter struct {
	IntegrationAccountID string
	CloudResourceType    string
	Region               string
	// Regions 非空时仅返回 region 在集合内的资源（多区域授权收口：
	// 未指定单 region 查询时按账号配置区域过滤，保证授权范围与查询过滤一致）。
	Regions    []string
	Keyword    string
	OwnerTeams []string
	Limit      int
}

// ResourceRepository 资源注册表持久化接口。
type ResourceRepository interface {
	Create(ctx context.Context, res *Resource) error
	ListAll(ctx context.Context) ([]Resource, error)
	ListByApplicationID(ctx context.Context, applicationID string) ([]Resource, error)
	// ListByApplicationIDPaged 按应用 + 分页过滤返回资源列表与总数。
	ListByApplicationIDPaged(ctx context.Context, applicationID string, filter ResourceFilter) ([]Resource, int64, error)
	// ListFilterOptions 返回当前应用下 cloud_resource_type / region 的去重字典值，按字典序升序。
	ListFilterOptions(ctx context.Context, applicationID string) (ResourceFilterOptions, error)
	GetByID(ctx context.Context, id string) (*Resource, error)
	// ListByExactNames 按资源显示名精确查询（大小写敏感）；用于证据候选身份解析，禁止调用方退化为模糊匹配。
	ListByExactNames(ctx context.Context, names []string) ([]Resource, error)
	// ListByCloudResourceID 按云厂商稳定 ID 查询云同步资源（可能跨账号/区域命中多条）。
	ListByCloudResourceID(ctx context.Context, cloudResourceID string) ([]Resource, error)
	// ListActiveByCloudLabel 按 labels 指定键值精确查询 active 云同步资源（限 20 条）。
	// 用于 CES 告警坐标与 CMDB cloud_resource_id 口径不一致的兜底（如 EVS 卷 ID 存在 labels.volume_id）。
	ListActiveByCloudLabel(ctx context.Context, key, value string) ([]Resource, error)
	// ListByPrivateIP 按私网 IP 一等标签精确查询同账号云同步资源（adr-cmdb-trust-provenance 决策 4）。
	// 只用于采集时内存阶段的网络身份关联；调用方不得在响应、日志或审计中回显完整 IP。
	ListByPrivateIP(ctx context.Context, integrationAccountID, region, privateIP string) ([]Resource, error)
	// ListCloudResourcesPaged 按账号发现云同步资源（仅 source=cloud_sync），按创建时间稳定排序。
	ListCloudResourcesPaged(ctx context.Context, filter CloudResourceFilter) ([]Resource, error)
	// SearchByKeyword 跨全部资源按名称/云标识等字段模糊检索（批次 J5a，AI assets.get）。
	// 不限定应用/来源（手工资源必须可命中）；确定性排序 name ASC, id ASC。
	SearchByKeyword(ctx context.Context, keyword string, limit int) ([]Resource, error)
	Update(ctx context.Context, res *Resource) error
	// UpdateVerification 只更新资源的验证状态字段，不触碰其他业务字段。
	UpdateVerification(ctx context.Context, id string, verified bool, source string, verifiedAt *time.Time) error
	Delete(ctx context.Context, id string) error
	CountByApplicationID(ctx context.Context, applicationID string) (int64, error)
	FindBestMatch(ctx context.Context, q ResourceMatchQuery) (*Resource, error)
	Count(ctx context.Context) (int64, error)
	FindByCloudKey(ctx context.Context, key CloudResourceKey) (*Resource, error)
	// UpsertCloudSyncWithLease 在同一事务内校验 batch_id + fencing_token 的 running 未过期租约后写入云同步资源。
	UpsertCloudSyncWithLease(ctx context.Context, res *Resource, batchID, fencingToken string) (created bool, err error)
	// UpsertCloudSyncBatchWithLease 在同一事务内校验一次租约后批量 upsert 云同步资源。
	// 用于替代逐资源事务：20,000 资源场景下按固定 chunk（如 500）批量写入，每 chunk 仅一次
	// SELECT ... FOR UPDATE 租约校验与一次批量 INSERT ... ON CONFLICT DO UPDATE，
	// 避免数万次事务与 DB 往返撞上 30 分钟硬超时。返回新增/更新计数（精确区分）。
	UpsertCloudSyncBatchWithLease(ctx context.Context, resources []*Resource, batchID, fencingToken string) (created, updated int, err error)
	// MarkStaleByAccountScopeExceptBatchWithLease 在同一事务内校验租约后执行逐类型 stale 标记。
	MarkStaleByAccountScopeExceptBatchWithLease(ctx context.Context, accountID, region, cloudResourceType, batchID, fencingToken string) (int64, error)
	// MarkStaleByAccountRegionExceptTypesWithLease 在同一事务内校验租约后执行反向 stale 标记。
	MarkStaleByAccountRegionExceptTypesWithLease(ctx context.Context, accountID, region string, exceptTypes []string, batchID, fencingToken string) (int64, error)
	// MarkStaleByAccountOutsideRegionsWithLease 在同一事务内校验租约后，把账号下 region 不在
	// 配置集合内的 active 云同步行标记 stale（多区域收口：区域移除生命周期）。
	MarkStaleByAccountOutsideRegionsWithLease(ctx context.Context, accountID string, regions []string, batchID, fencingToken string) (int64, error)
	// PatchCloudSyncLabelsBatchWithLease 在同一事务内校验一次租约后，按 cloud key 批量更新已落库云同步资源的 labels。
	// 仅更新 source='cloud_sync' 且本轮已 upsert（last_synced_at >= batch.StartedAt）的 active 资源，
	// 用于 hybrid 第二阶段增强 label 回写，见 ops/huawei-ces-sync-contract.md §8.2。
	// 返回实际更新行数；租约丢失返回 ErrLeaseLost。本方法只 patch labels 列，不影响 created/updated 计数。
	PatchCloudSyncLabelsBatchWithLease(ctx context.Context, patches []CloudSyncLabelPatch, batchID, fencingToken string) (int, error)
}

// SyncBatchRepository 同步批次持久化接口。
type SyncBatchRepository interface {
	Create(ctx context.Context, batch *SyncBatch) error
	Update(ctx context.Context, batch *SyncBatch) error
	// FinalizeSuccess 在同一事务内完成：
	// 1) 按 batch_id + fencing_token 校验未过期 running 租约；
	// 2) 将批次标记为 success 并清空租约；
	// 3) 将本轮已写入的 active 资源 sync_batch_id 提升为本批次。
	// 返回被提升的资源数。若租约丢失返回 ErrLeaseLost。
	FinalizeSuccess(ctx context.Context, batch *SyncBatch, accountID string, syncedSince time.Time) (int64, error)
	GetByID(ctx context.Context, batchID string) (*SyncBatch, error)
	List(ctx context.Context, filter SyncBatchFilter) ([]SyncBatch, int64, error)
	// ReapExpiredRunning 将指定账号下租约已过期的 running 批次标记为 failed，
	// 释放账号级 running 槽位，避免崩溃批次导致后续同步永久 409。
	// now 为判定基准时间（UTC）。返回被 reap 的批次摘要（含 triggered_by），
	// 供应用层写 sync_reaped 审计时把 actor 归属到原操作者。
	ReapExpiredRunning(ctx context.Context, accountID string, now time.Time) ([]ReapedSyncBatch, error)
	// ReapAllExpiredRunning 将所有账号下租约已过期的 running 批次标记为 failed，
	// 供后台定时 reaper 调用，保证无人再触发同步的账号也能自愈。
	// now 为判定基准时间（UTC）。返回被 reap 的批次摘要（含 triggered_by），
	// 供应用层写 sync_reaped 审计时把 actor 归属到原操作者。
	ReapAllExpiredRunning(ctx context.Context, now time.Time) ([]ReapedSyncBatch, error)
	// RenewLease 续租 running 批次：按 batch_id + fencing_token 校验租约所有权，
	// 并要求租约未过期（lease_expires_at >= now）；成功时把 lease_expires_at 置为 now+ttl、updated_at=now。
	// 过期后不可复活：批次已终态、被 reap、token 不匹配或租约已过期时返回 ErrLeaseLost。ttl 为续租有效期。
	RenewLease(ctx context.Context, batchID, fencingToken string, now time.Time, ttl time.Duration) error
	// CheckLeaseOwned 校验当前后台任务仍持有 running 租约；写操作前调用。
	CheckLeaseOwned(ctx context.Context, batchID, fencingToken string, now time.Time) error
}

// SyncBatchFilter 同步批次列表过滤。
type SyncBatchFilter struct {
	IntegrationAccountID string
	// OwnerTeams 用于数据范围过滤：非空时仅返回账号 owner_team 在此集合内的批次
	//（通过子查询 integration_account 过滤，不在 asset 层 join 模型）。
	OwnerTeams []string
	Limit      int
	Offset     int
}

// MatchRuleFilter 匹配规则列表分页过滤（对应 ops/cloud-observability-contract.md §5.5 标准分页查询）。
type MatchRuleFilter struct {
	Limit  int
	Offset int
}

// MatchRuleRepository 匹配规则持久化接口。
type MatchRuleRepository interface {
	Create(ctx context.Context, rule *MatchRule) error
	List(ctx context.Context) ([]MatchRule, error)
	// ListPaged 按分页过滤返回匹配规则列表与总数（保持 priority DESC, created_at ASC 排序）。
	ListPaged(ctx context.Context, filter MatchRuleFilter) ([]MatchRule, int64, error)
	ListEnabledByPriority(ctx context.Context) ([]MatchRule, error)
	GetByID(ctx context.Context, id string) (*MatchRule, error)
	Update(ctx context.Context, rule *MatchRule) error
	Delete(ctx context.Context, id string) error
	CountByApplicationID(ctx context.Context, applicationID string) (int64, error)
	CountByResourceID(ctx context.Context, resourceID string) (int64, error)
}
