package huawei

import (
	"context"
	"fmt"
	"strings"
	"time"

	integdomain "github.com/734965549/aiops/internal/integration/domain"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/internal/observability/domain"
	"github.com/734965549/aiops/internal/observability/infrastructure/provider/fake"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
)

// Adapter 华为云只读观测 Adapter；auth_type=ak_sk 时指标、资源发现与告警规则走真实 API，其余真实凭据账号的非指标能力返回 unsupported。
type Adapter struct {
	inner       *fake.Provider
	credentials *CredentialProvider
	ces         MetricDataClient
	resources   ResourceDiscoveryClient
	cesFullSync CESResourceDiscoveryClient
	alarmPull   AlarmHistoryPullClient
	ruleList    AlarmRuleListClient
	// ruleResourceList 查询规则完整关联资源（ListAlarmRuleResources）：
	// ListAlarmRules 的资源字段通常为空，全部资源/云产品级规则必须走该接口。
	ruleResourceList AlarmRuleResourceLister
	// ruleResources 把资源分组型规则展开为实例维度样本，供规则体检按实例取数。
	ruleResources RuleResourceResolver
	lts           LogSearchClient
	apmSpans      SpanSearchClient
	apmTopology   EnvTopologyClient
	// processDiscovery 进程发现客户端（X6 W10b）；nil 时生产默认 CES 实现。
	processDiscovery ProcessMetricsDiscoveryClient
}

func NewAdapter(credentials *CredentialProvider, ces MetricDataClient, resources ResourceDiscoveryClient) *Adapter {
	if ces == nil {
		ces = NewCESClient()
	}
	if resources == nil {
		resources = NewResourceClient()
	}
	return &Adapter{
		inner:            fake.New(string(integdomain.ProviderHuaweiCloud)),
		credentials:      credentials,
		ces:              ces,
		resources:        resources,
		cesFullSync:      NewCESResourceClient(),
		alarmPull:        NewCESAlarmHistoryClient(),
		ruleList:         NewCESAlarmRuleListClient(),
		ruleResourceList: NewCESAlarmRuleResourceLister(),
		ruleResources:    NewCESRuleResourceResolver(),
		lts:              NewLTSClient(),
		apmSpans:         NewAPMClient(),
		apmTopology:      NewAPMClient(),
	}
}

// WithAPMClients 注入 APM span/拓扑查询客户端，主要用于测试。
func (a *Adapter) WithAPMClients(spans SpanSearchClient, topology EnvTopologyClient) *Adapter {
	if spans != nil {
		a.apmSpans = spans
	}
	if topology != nil {
		a.apmTopology = topology
	}
	return a
}

// WithLTSClient 注入 LTS 日志查询客户端，主要用于测试。
func (a *Adapter) WithLTSClient(client LogSearchClient) *Adapter {
	if client != nil {
		a.lts = client
	}
	return a
}

// WithAlarmRuleResourceLister 注入规则资源查询客户端，主要用于测试。
func (a *Adapter) WithAlarmRuleResourceLister(client AlarmRuleResourceLister) *Adapter {
	if client != nil {
		a.ruleResourceList = client
	}
	return a
}

// WithRuleResourceResolver 注入规则资源分组展开器，主要用于测试。
func (a *Adapter) WithRuleResourceResolver(resolver RuleResourceResolver) *Adapter {
	if resolver != nil {
		a.ruleResources = resolver
	}
	return a
}

// WithAlarmRuleList 注入告警规则查询客户端，主要用于测试。
func (a *Adapter) WithAlarmRuleList(client AlarmRuleListClient) *Adapter {
	if client != nil {
		a.ruleList = client
	}
	return a
}

// WithAlarmHistoryPull 注入告警记录拉取客户端，主要用于测试。
func (a *Adapter) WithAlarmHistoryPull(client AlarmHistoryPullClient) *Adapter {
	if client != nil {
		a.alarmPull = client
	}
	return a
}

// WithCESResourceDiscovery 注入自定义 CES 资源发现客户端，主要用于测试。
func (a *Adapter) WithCESResourceDiscovery(client CESResourceDiscoveryClient) *Adapter {
	if client != nil {
		a.cesFullSync = client
	}
	return a
}

func (a *Adapter) ProviderType() string { return string(integdomain.ProviderHuaweiCloud) }

func (a *Adapter) QueryMetrics(ctx context.Context, pctx domain.ProviderContext, q domain.MetricQuery) ([]domain.MetricSeries, error) {
	authType := integdomain.AuthType(strings.TrimSpace(pctx.Account.AuthType))
	switch authType {
	case integdomain.AuthNone:
		return a.inner.QueryMetrics(ctx, pctx, q)
	case integdomain.AuthAKSK:
		return a.queryMetricsCES(ctx, pctx, q)
	case integdomain.AuthAgency:
		return nil, apperr.Wrap(domain.ErrCapabilityUnsupported, apperr.CodeFailedPrecondition, "huawei metrics query with agency auth is not implemented yet")
	default:
		return nil, apperr.New(apperr.CodeFailedPrecondition, "unsupported auth type for huawei observability")
	}
}

func (a *Adapter) queryMetricsCES(ctx context.Context, pctx domain.ProviderContext, q domain.MetricQuery) ([]domain.MetricSeries, error) {
	if a == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei adapter is not configured")
	}
	if err := validateCESMetricQuery(pctx, q); err != nil {
		return nil, err
	}
	if a.credentials == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei credential provider is not configured")
	}
	cesQuery, err := MapMetricQuery(q)
	if err != nil {
		return nil, err
	}
	cred, err := a.credentials.ResolveAKSK(ctx, pctx.Account)
	if err != nil {
		return nil, err
	}
	region := strings.TrimSpace(q.Region)
	cfg := obsapp.ParseSyncModeConfig(pctx.Account.ExtraConfig)
	projectID := strings.TrimSpace(q.ProjectID)
	if projectID == "" {
		projectID = cfg.ResolveProjectID(region, strings.TrimSpace(pctx.Account.ProjectID))
	}
	if projectID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "project_id is required")
	}
	result, err := a.ces.QueryMetricData(ctx, cred, projectID, region, cesQuery)
	if err != nil {
		return nil, err
	}
	series := MapMetricDataResult(q, result)
	for i := range series {
		series[i].QueryProjectID = projectID
		series[i].QueryPeriod = int(cesQuery.Period)
		series[i].QueryAggregator = cesQuery.Filter
	}
	return series, nil
}

func (a *Adapter) SearchLogs(ctx context.Context, pctx domain.ProviderContext, q domain.LogQuery) ([]domain.LogEntry, error) {
	authType := integdomain.AuthType(strings.TrimSpace(pctx.Account.AuthType))
	switch authType {
	case integdomain.AuthNone:
		return a.inner.SearchLogs(ctx, pctx, q)
	case integdomain.AuthAKSK:
		return a.searchLogsLTS(ctx, pctx, q)
	case integdomain.AuthAgency:
		return nil, apperr.Wrap(domain.ErrCapabilityUnsupported, apperr.CodeFailedPrecondition, "huawei logs query with agency auth is not implemented yet")
	default:
		return nil, apperr.New(apperr.CodeFailedPrecondition, "unsupported auth type for huawei observability")
	}
}

func (a *Adapter) QueryTraces(ctx context.Context, pctx domain.ProviderContext, q domain.TraceQuery) ([]domain.TraceSpan, error) {
	authType := integdomain.AuthType(strings.TrimSpace(pctx.Account.AuthType))
	switch authType {
	case integdomain.AuthNone:
		return a.inner.QueryTraces(ctx, pctx, q)
	case integdomain.AuthAKSK:
		return a.queryTracesAPM(ctx, pctx, q)
	case integdomain.AuthAgency:
		return nil, apperr.Wrap(domain.ErrCapabilityUnsupported, apperr.CodeFailedPrecondition, "huawei traces query with agency auth is not implemented yet")
	default:
		return nil, apperr.New(apperr.CodeFailedPrecondition, "unsupported auth type for huawei observability")
	}
}

func (a *Adapter) QueryTopology(ctx context.Context, pctx domain.ProviderContext, q domain.TopologyQuery) (*domain.TopologySnapshot, error) {
	authType := integdomain.AuthType(strings.TrimSpace(pctx.Account.AuthType))
	switch authType {
	case integdomain.AuthNone:
		return a.inner.QueryTopology(ctx, pctx, q)
	case integdomain.AuthAKSK:
		return a.queryTopologyAPM(ctx, pctx, q)
	case integdomain.AuthAgency:
		return nil, apperr.Wrap(domain.ErrCapabilityUnsupported, apperr.CodeFailedPrecondition, "huawei topology query with agency auth is not implemented yet")
	default:
		return nil, apperr.New(apperr.CodeFailedPrecondition, "unsupported auth type for huawei observability")
	}
}

func (a *Adapter) ListResources(ctx context.Context, pctx domain.ProviderContext, q domain.AssetDiscoveryQuery) ([]domain.CloudResource, bool, error) {
	authType := integdomain.AuthType(strings.TrimSpace(pctx.Account.AuthType))
	switch authType {
	case integdomain.AuthNone:
		resources, _, err := a.inner.ListResources(ctx, pctx, q)
		return resources, false, err
	case integdomain.AuthAKSK:
		return a.listResourcesReal(ctx, pctx, q)
	case integdomain.AuthAgency:
		return nil, false, apperr.Wrap(domain.ErrCapabilityUnsupported, apperr.CodeFailedPrecondition, "huawei assets query with agency auth is not implemented yet")
	default:
		return nil, false, apperr.New(apperr.CodeFailedPrecondition, "unsupported auth type for huawei observability")
	}
}

func (a *Adapter) listResourcesReal(ctx context.Context, pctx domain.ProviderContext, q domain.AssetDiscoveryQuery) ([]domain.CloudResource, bool, error) {
	if a == nil || a.credentials == nil || a.resources == nil {
		return nil, false, apperr.New(apperr.CodeUnavailable, "huawei resource adapter is not configured")
	}
	region := strings.TrimSpace(q.Region)
	if region == "" && len(pctx.Account.Regions) > 0 {
		region = strings.TrimSpace(pctx.Account.Regions[0])
	}
	if region == "" {
		return nil, false, apperr.New(apperr.CodeInvalidArgument, "region is required")
	}
	cfg := obsapp.ParseSyncModeConfig(pctx.Account.ExtraConfig)
	projectID := cfg.ResolveProjectID(region, strings.TrimSpace(pctx.Account.ProjectID))
	if projectID == "" {
		return nil, false, apperr.New(apperr.CodeInvalidArgument, "project_id is required")
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 100
	}
	cred, err := a.credentials.ResolveAKSK(ctx, pctx.Account)
	if err != nil {
		return nil, false, err
	}
	// 截断探测已在客户端内部完成（按 budget+1 拉取），Truncated 即 hasMore，
	// 避免 Asset Sync 通用路径把未返回资源误标 stale，见 §13.1。
	var resources []domain.CloudResource
	var hasMore bool
	resourceType := strings.ToLower(strings.TrimSpace(q.ResourceType))
	if resourceType != "" {
		result, err := a.resources.ListTypeResources(ctx, cred, projectID, region, resourceType, limit, cfg.EnterpriseProjectID)
		if err != nil {
			return nil, false, err
		}
		resources = result.Resources
		hasMore = result.Truncated
	} else {
		// 未指定类型的交互查询：共享 limit 预算逐类型扫描的混合视图。
		// 任一类型截断或预算耗尽即 hasMore——交互查询不参与 stale 门控，
		// 不需要逐类型权威语义；全量同步的逐类型口径走 ListAllResources。
		for _, t := range supportedCloudResourceTypes {
			if len(resources) >= limit {
				hasMore = true
				break
			}
			remaining := limit - len(resources)
			result, err := a.resources.ListTypeResources(ctx, cred, projectID, region, t, remaining, cfg.EnterpriseProjectID)
			if err != nil {
				return nil, false, err
			}
			resources = append(resources, result.Resources...)
			if result.Truncated {
				hasMore = true
				break
			}
		}
	}
	keyword := strings.ToLower(strings.TrimSpace(q.Keyword))
	if keyword == "" {
		return resources, hasMore, nil
	}
	// 关键字过滤后 hasMore 语义不再可靠（已取出的子集被进一步收窄），保守返回 false。
	filtered := make([]domain.CloudResource, 0, len(resources))
	for _, item := range resources {
		if strings.Contains(strings.ToLower(item.Name), keyword) ||
			strings.Contains(strings.ToLower(item.ProviderRef), keyword) {
			filtered = append(filtered, item)
		}
	}
	return filtered, false, nil
}

func (a *Adapter) ListAlertRules(ctx context.Context, pctx domain.ProviderContext, q domain.AlertRuleQuery) ([]domain.AlertRule, error) {
	authType := integdomain.AuthType(strings.TrimSpace(pctx.Account.AuthType))
	switch authType {
	case integdomain.AuthNone:
		return a.inner.ListAlertRules(ctx, pctx, q)
	case integdomain.AuthAKSK:
		return a.listAlertRulesReal(ctx, pctx, q)
	case integdomain.AuthAgency:
		return nil, apperr.Wrap(domain.ErrCapabilityUnsupported, apperr.CodeFailedPrecondition, "huawei alert rules query with agency auth is not implemented yet")
	default:
		return nil, apperr.New(apperr.CodeFailedPrecondition, "unsupported auth type for huawei observability")
	}
}

// listAlertRulesReal 按 namespace 批量拉取真实 CES 规则；keyword 在本地按名称/描述过滤。
// projectID 解析与 queryMetricsCES 同模式（extra_config region 映射优先）。
func (a *Adapter) listAlertRulesReal(ctx context.Context, pctx domain.ProviderContext, q domain.AlertRuleQuery) ([]domain.AlertRule, error) {
	if a == nil || a.credentials == nil || a.ruleList == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei alarm rule list adapter is not configured")
	}
	region := strings.TrimSpace(q.Region)
	if region == "" && len(pctx.Account.Regions) > 0 {
		region = strings.TrimSpace(pctx.Account.Regions[0])
	}
	if region == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "region is required")
	}
	if len(pctx.Account.Regions) > 0 && !containsRegion(pctx.Account.Regions, region) {
		return nil, apperr.New(apperr.CodeInvalidArgument, "region is not configured for account")
	}
	namespace := strings.TrimSpace(q.Namespace)
	if namespace == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "namespace is required")
	}
	cfg := obsapp.ParseSyncModeConfig(pctx.Account.ExtraConfig)
	projectID := cfg.ResolveProjectID(region, strings.TrimSpace(pctx.Account.ProjectID))
	if projectID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "project_id is required")
	}
	cred, err := a.credentials.ResolveAKSK(ctx, pctx.Account)
	if err != nil {
		return nil, err
	}
	fetchLimit := q.Limit
	if fetchLimit <= 0 || fetchLimit > ruleListCapMax {
		fetchLimit = ruleListCapMax
	}
	if strings.TrimSpace(q.Keyword) != "" {
		// keyword 本地过滤发生在分页结果之后；先取上限，避免前 50 条不命中时漏掉后面的规则。
		fetchLimit = ruleListCapMax
	}
	rules, err := a.ruleList.ListRules(ctx, cred, projectID, region, namespace, fetchLimit)
	if err != nil {
		return nil, err
	}
	rules = filterAlertRulesByKeyword(rules, q.Keyword)
	if q.Limit > 0 && len(rules) > q.Limit {
		rules = rules[:q.Limit]
	}
	a.fillRuleResources(ctx, cred, projectID, region, rules)
	a.expandRuleResources(ctx, cred, projectID, region, rules)
	return rules, nil
}

func filterAlertRulesByKeyword(rules []domain.AlertRule, keyword string) []domain.AlertRule {
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	if keyword == "" {
		return rules
	}
	out := make([]domain.AlertRule, 0, len(rules))
	for _, rule := range rules {
		if strings.Contains(strings.ToLower(rule.Name), keyword) ||
			strings.Contains(strings.ToLower(rule.Description), keyword) {
			out = append(out, rule)
		}
	}
	return out
}

// ListAllResources 云资源全量同步发现，按 sync_mode 路由。
// auth_type=ak_sk: ces/hybrid 走 CES 资源分组全量发现；native 走旧 ECS/CCE/RDS/ELB resource client。
// auth_type=none: 委托 fake；auth_type=agency: 阶段一返回 unsupported。
func (a *Adapter) ListAllResources(ctx context.Context, pctx domain.ProviderContext, q obsapp.AssetFullSyncQuery) ([]domain.CloudResource, *obsapp.CloudSyncSummary, error) {
	authType := integdomain.AuthType(strings.TrimSpace(pctx.Account.AuthType))
	switch authType {
	case integdomain.AuthNone:
		resources, _, err := a.inner.ListResources(ctx, pctx, domain.AssetDiscoveryQuery{
			AccountID: q.AccountID, Provider: q.Provider, Region: q.Region, Limit: q.MaxResources,
		})
		if err != nil {
			return nil, nil, err
		}
		// fake 路径 scope 非权威：显式标记 sync_mode=fake，避免被 sync_service 当作权威 CES
		// 触发反向 stale（误把未在本轮返回的旧资产标记 stale），见 §13.1。
		return resources, &obsapp.CloudSyncSummary{Region: q.Region, SyncMode: obsapp.SyncModeFake, Discovered: len(resources)}, nil
	case integdomain.AuthAKSK:
		return a.listAllResourcesReal(ctx, pctx, q)
	case integdomain.AuthAgency:
		return nil, nil, apperr.Wrap(domain.ErrCapabilityUnsupported, apperr.CodeFailedPrecondition, "huawei full sync with agency auth is not implemented yet")
	default:
		return nil, nil, apperr.New(apperr.CodeFailedPrecondition, "unsupported auth type for huawei full sync")
	}
}

// listAllResourcesReal 真实账号全量发现，按 SyncModeConfig 路由 ces/native。
func (a *Adapter) listAllResourcesReal(ctx context.Context, pctx domain.ProviderContext, q obsapp.AssetFullSyncQuery) ([]domain.CloudResource, *obsapp.CloudSyncSummary, error) {
	if a == nil || a.credentials == nil {
		return nil, nil, apperr.New(apperr.CodeUnavailable, "huawei resource adapter is not configured")
	}
	region := strings.TrimSpace(q.Region)
	if region == "" && len(pctx.Account.Regions) > 0 {
		region = strings.TrimSpace(pctx.Account.Regions[0])
	}
	if region == "" {
		return nil, nil, apperr.New(apperr.CodeInvalidArgument, "region is required")
	}
	cred, err := a.credentials.ResolveAKSK(ctx, pctx.Account)
	if err != nil {
		return nil, nil, err
	}
	cfg := obsapp.ParseSyncModeConfig(pctx.Account.ExtraConfig)
	projectID, projectFallback := cfg.ResolveProjectIDWithFallback(region, strings.TrimSpace(pctx.Account.ProjectID))
	if projectID == "" {
		return nil, nil, apperr.New(apperr.CodeInvalidArgument, "project_id is required")
	}
	projectIDSource := "explicit"
	if projectFallback {
		projectIDSource = "fallback"
	}
	// 多区域收口：账号级全局资源（dns 公网域名）只在规范区域入账。规范区域取账号配置
	// 区域按字典序最小者——与配置顺序无关、跨批次稳定。仅当扫描区域属于账号配置区域
	// 且非规范区域时置 hints；adhoc 单区域扫描（不在账号区域集合内）保持全量历史行为。
	scanHints := NativeScanHints{}
	if canonical := canonicalGlobalScanRegion(pctx.Account.Regions); canonical != "" &&
		regionInAccountRegions(pctx.Account.Regions, region) && !strings.EqualFold(region, canonical) {
		scanHints.CanonicalGlobalRegion = canonical
	}
	var resources []domain.CloudResource
	var summary *obsapp.CloudSyncSummary
	switch cfg.Mode {
	case obsapp.SyncModeNative:
		resources, summary, err = a.listAllResourcesNative(ctx, cred, projectID, region, q, cfg, scanHints)
	case obsapp.SyncModeHybrid:
		resources, summary, err = a.listAllResourcesHybrid(ctx, cred, projectID, region, q, cfg)
	default:
		// ces / 未知值均走 CES 全量发现。
		resources, summary, err = a.listAllResourcesCES(ctx, cred, projectID, region, q, cfg)
	}
	// 成功 scope 摘要同样暴露 project_id 解析来源，与 planned scope 口径一致（多区域收口 P1-5）。
	if summary != nil {
		summary.ProjectIDSource = projectIDSource
	}
	return resources, summary, err
}

// listAllResourcesCES 走 CES 资源分组全量发现，见 §8.1。
func (a *Adapter) listAllResourcesCES(ctx context.Context, cred AKSKCredential, projectID, region string, q obsapp.AssetFullSyncQuery, cfg obsapp.SyncModeConfig) ([]domain.CloudResource, *obsapp.CloudSyncSummary, error) {
	if a.cesFullSync == nil {
		return nil, nil, apperr.New(apperr.CodeUnavailable, "huawei ces resource discovery client is not configured")
	}
	req := CESResourceDiscoveryRequest{
		ProjectID:           projectID,
		Region:              region,
		EnterpriseProjectID: cfg.EnterpriseProjectID,
		ResourceGroupName:   cfg.ResolveResourceGroupName(region),
		ResourceGroupID:     cfg.ResolveResourceGroupID(region),
		MaxResources:        effectiveMaxResources(q.MaxResources, cfg.RawFetchedCountBudget),
	}
	result, err := a.cesFullSync.ListCESResources(ctx, cred, req)
	if err != nil {
		return nil, nil, err
	}
	summary := &obsapp.CloudSyncSummary{
		Region:                 region,
		ProjectID:              projectID,
		SyncMode:               cfg.Mode,
		ResourceGroupID:        result.Summary.ResourceGroupID,
		ResourceGroupName:      result.Summary.ResourceGroupName,
		ResourceGroupSelection: result.Summary.ResourceGroupSelection,
		CESTotal:               result.Summary.CESTotal,
		// discovery 阶段产出的计数字段透传；persisted/persist_failed 留给 Asset 层 upsert 后填充。
		RawFetchedCount:       result.Summary.RawFetchedCount,
		MappedCount:           result.Summary.MappedCount,
		UniqueDiscoveredCount: result.Summary.UniqueDiscoveredCount,
		DuplicateCount:        result.Summary.DuplicateCount,
		Discovered:            result.Summary.Discovered,
		FailedScopes:          append([]string(nil), result.Summary.FailedScopes...),
		SuccessfulTypes:       append([]string(nil), result.Summary.SuccessfulTypes...),
		QueryFailedTypes:      append([]string(nil), result.Summary.QueryFailedTypes...),
		UnknownNamespaceCount: result.Summary.UnknownNamespaceCount,
		InvalidResourceCount:  result.Summary.InvalidResourceCount,
		ConversionFailedTypes: append([]string(nil), result.Summary.ConversionFailedTypes...),
		ProductNamesEmpty:     result.Summary.ProductNamesEmpty,
		ResourceLevel:         result.Summary.ResourceLevel,
		ResourceGroupCount:    result.Summary.ResourceGroupCount,
		// dimension 级资源组覆盖数与对账不符组名透传，见 dimension 组支持方案 §4.6/§4.7。
		DimensionGroupCount:     result.Summary.DimensionGroupCount,
		GroupCoverageMismatches: append([]string(nil), result.Summary.GroupCoverageMismatches...),
		ScopeIncomplete:         result.Summary.ScopeIncomplete,
		MaxResourcesReached:     result.Summary.MaxResourcesReached,
	}
	return result.Resources, summary, nil
}

// listAllResourcesHybrid 仅执行 CES 全量发现并返回基础资源，见 §8.2。
// hybrid 的原生 API 增强已拆分为独立第二阶段 EnrichAllResources，由 Asset 层在基础资源落库后调用，
// 保证“增强失败不影响基础入库”。本方法不再在 provider 内捆绑增强，等价于 ces 发现路径。
func (a *Adapter) listAllResourcesHybrid(ctx context.Context, cred AKSKCredential, projectID, region string, q obsapp.AssetFullSyncQuery, cfg obsapp.SyncModeConfig) ([]domain.CloudResource, *obsapp.CloudSyncSummary, error) {
	return a.listAllResourcesCES(ctx, cred, projectID, region, q, cfg)
}

// EnrichAllResources 是 hybrid 第二阶段独立增强入口，见 §8.2。
// 在 Asset 层基础资源落库后调用：按 cloud_resource_type 分组，对已授权类型调用原生 API 补充详情，
// 按 ProviderRef 匹配原生资源，合并 labels（不覆盖已有 CES label）。
// 返回增强摘要与实际合并了 label 的资源子集（Enriched），供调用方带租约回写 labels。
// 增强失败只记录 EnrichmentFailedTypes，不丢弃 CES 资源，不影响基础计数与 stale 门控。
func (a *Adapter) EnrichAllResources(ctx context.Context, _ obsapp.Actor, q obsapp.AssetFullSyncQuery, resources []domain.CloudResource) (*obsapp.AssetFullSyncEnrichmentResult, error) {
	if a == nil || a.credentials == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei resource adapter is not configured")
	}
	if q.Account == nil {
		return nil, apperr.New(apperr.CodeInvalidArgument, "account snapshot is required for enrichment")
	}
	region := strings.TrimSpace(q.Region)
	if region == "" && len(q.Account.Regions) > 0 {
		region = strings.TrimSpace(q.Account.Regions[0])
	}
	if region == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "region is required")
	}
	cred, err := a.credentials.ResolveAKSK(ctx, *q.Account)
	if err != nil {
		return nil, err
	}
	cfg := obsapp.ParseSyncModeConfig(q.Account.ExtraConfig)
	projectID := cfg.ResolveProjectID(region, strings.TrimSpace(q.Account.ProjectID))
	if projectID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "project_id is required")
	}
	summary := obsapp.CloudSyncSummary{Region: region, ProjectID: projectID, SyncMode: obsapp.SyncModeHybrid}
	enriched := a.enrichResources(ctx, cred, projectID, region, resources, &summary, effectiveMaxResources(q.MaxResources, cfg.MaxResources))
	return &obsapp.AssetFullSyncEnrichmentResult{Summary: summary, Enriched: enriched}, nil
}

// enrichResources 对 CES 发现的资源按类型调用原生 API 补充详情，见 §8.2。
// 按 ProviderRef 匹配原生资源，合并 labels（不覆盖已有 CES label）。
// 增强失败只记录 EnrichmentFailedTypes，不丢弃 CES 资源。
// 返回实际合并了 label 的资源子集（已在原切片上原地合并，返回值为这些资源的拷贝）。
// listAllResourcesNative native 全类型发现路径（native-first N2 重写，见 §8.3 与
// docs/adr-huawei-native-first-sync.md 决策 2）：
//
//   - 类型循环扩展为 supportedCloudResourceTypes 全量 29 类，逐类型独立枚举互不影响；
//     单类失败记 FailedScopes+QueryFailedTypes 显式可见（权限欠配不再静默缺类）；
//   - 预算模型：逐类型独立预算（per_type_budget，默认 2000/类型/region）+ 全局总量保险丝
//     （max_resources，默认 20000/region）；大类型不再饿死小类型。保险丝耗尽后剩余类型
//     登记 not_scanned，本轮状态未知；
//   - stale 门控：只有 Complete（分页拉到底、无子服务失败、未触及预算）的类型计入
//     SuccessfulTypes；truncated/partial 类型资源有效可入库但禁止该类型 stale。
//     逐类型截断是类型级事件，不清空其他类型的权威——与 CES 混合行截断语义区分；
//   - 逐类型明细全量登记 TypeResults（含 not_scanned），供批次摘要与 asset 层门控判别。
func (a *Adapter) listAllResourcesNative(ctx context.Context, cred AKSKCredential, projectID, region string, q obsapp.AssetFullSyncQuery, cfg obsapp.SyncModeConfig, scanHints NativeScanHints) ([]domain.CloudResource, *obsapp.CloudSyncSummary, error) {
	if a.resources == nil {
		return nil, nil, apperr.New(apperr.CodeUnavailable, "huawei resource client is not configured")
	}
	globalBudget := effectiveMaxResources(q.MaxResources, cfg.MaxResources)
	perTypeBudget := cfg.PerTypeBudget
	if perTypeBudget <= 0 {
		perTypeBudget = obsapp.DefaultPerTypeBudget
	}
	summary := &obsapp.CloudSyncSummary{Region: region, ProjectID: projectID, SyncMode: obsapp.SyncModeNative}
	out := make([]domain.CloudResource, 0, min(globalBudget, 4096))
	var failedScopes []string
	globalRemaining := globalBudget
	fuseExhausted := false
	for _, t := range supportedCloudResourceTypes {
		if fuseExhausted || globalRemaining <= 0 {
			// 全局保险丝耗尽：后续类型不再扫描。必须标记上限达到并逐类型登记 not_scanned——
			// 未扫描类型本轮状态未知，不进 SuccessfulTypes 天然保守，见 ADR 决策 2。
			fuseExhausted = true
			summary.MaxResourcesReached = true
			summary.TypeResults = append(summary.TypeResults, obsapp.CloudSyncTypeResult{Type: t, Status: obsapp.TypeStatusNotScanned})
			continue
		}
		budget := min(perTypeBudget, globalRemaining)
		result, err := a.resources.ListTypeResources(ctx, cred, projectID, region, t, budget, cfg.EnterpriseProjectID, scanHints)
		if err != nil {
			failedScopes = append(failedScopes, fmt.Sprintf("%s/%s: %s", region, t, apperr.FromError(err).Message))
			summary.QueryFailedTypes = appendUniqueString(summary.QueryFailedTypes, t)
			summary.TypeResults = append(summary.TypeResults, obsapp.CloudSyncTypeResult{Type: t, Status: obsapp.TypeStatusQueryFailed})
			logger.From(ctx).Warn("huawei native sync type failed",
				logger.String("region", region),
				logger.String("resource_type", t),
				logger.String("error_code", string(apperr.CodeOf(err))),
			)
			continue
		}
		status := obsapp.TypeStatusComplete
		switch {
		case result.Truncated:
			// 逐类型预算截断：资源已按 budget 裁剪入库，但该类型不计入 SuccessfulTypes——
			// 云端仍可能有更多资源，禁止该类型 stale，见 §13.1。
			status = obsapp.TypeStatusTruncated
			summary.MaxResourcesReached = true
		case result.Partial:
			// 子服务部分失败（如 dms.kafka）：已返回资源有效可入库，但枚举不完整，禁止该类型 stale。
			status = obsapp.TypeStatusPartial
		default:
			summary.SuccessfulTypes = appendUniqueString(summary.SuccessfulTypes, t)
		}
		summary.TypeResults = append(summary.TypeResults, obsapp.CloudSyncTypeResult{Type: t, Status: status, Discovered: len(result.Resources)})
		out = append(out, result.Resources...)
		globalRemaining -= len(result.Resources)
	}
	// 全部类型都失败（无任何产出且无成功类型）则返回错误，避免空结果被误当作"云端无资源"而触发 stale。
	// 注意：截断/部分失败产出了资源不算"全部失败"；权限欠配只要还有一个类型调得通就显式可见地部分成功。
	if len(summary.SuccessfulTypes) == 0 && len(out) == 0 {
		return nil, nil, apperr.New(apperr.CodeUnavailable, fmt.Sprintf("huawei native sync failed for all types in region %s", region))
	}
	summary.Discovered = len(out)
	summary.FailedScopes = failedScopes
	// N4a CES 观测增强覆盖（opt-in）：native 发现完成后追加一轮 CES 分组发现，
	// 把 ces_status/ces_event_status/tag.*/resource_group_* 按键值空间合并进 native 行。
	// best-effort：失败只登记 ces_overlay_error，不污染 native 发现权威与 stale 语义。
	if cfg.CESOverlay && len(out) > 0 {
		matched, overlayErr, overlayTruncated := a.applyCESOverlay(ctx, cred, projectID, region,
			effectiveMaxResources(q.MaxResources, cfg.RawFetchedCountBudget), cfg, out)
		summary.CESOverlayMatched = matched
		summary.CESOverlayError = overlayErr
		summary.CESOverlayTruncated = overlayTruncated
	}
	return out, summary, nil
}

// canonicalGlobalScanRegion 账号级全局资源的规范入账区域：配置区域按字典序（大小写不敏感）
// 最小者。与配置顺序无关，保证跨批次/跨 region 扫描顺序稳定。
func canonicalGlobalScanRegion(regions []string) string {
	canonical := ""
	for _, r := range regions {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		if canonical == "" || strings.ToLower(r) < strings.ToLower(canonical) {
			canonical = r
		}
	}
	return canonical
}

// regionInAccountRegions 大小写不敏感判断扫描区域是否属于账号配置区域集合。
func regionInAccountRegions(regions []string, region string) bool {
	region = strings.TrimSpace(region)
	if region == "" {
		return false
	}
	for _, r := range regions {
		if strings.EqualFold(strings.TrimSpace(r), region) {
			return true
		}
	}
	return false
}

func effectiveMaxResources(requested, configured int) int {
	if configured <= 0 {
		configured = obsapp.DefaultMaxResources
	}
	if configured > obsapp.MaxConfiguredResources {
		configured = obsapp.MaxConfiguredResources
	}
	if requested > 0 && requested < configured {
		return requested
	}
	return configured
}

// requireFakeOnlyCapability 已配置真实凭据的账号不得返回 fake 样本，避免误当作云端数据。
func (a *Adapter) requireFakeOnlyCapability(pctx domain.ProviderContext, capability string) error {
	authType := integdomain.AuthType(strings.TrimSpace(pctx.Account.AuthType))
	switch authType {
	case integdomain.AuthNone:
		return nil
	case integdomain.AuthAKSK, integdomain.AuthAgency:
		return apperr.Wrap(domain.ErrCapabilityUnsupported, apperr.CodeFailedPrecondition,
			fmt.Sprintf("huawei %s query is not implemented yet", capability))
	default:
		return apperr.New(apperr.CodeFailedPrecondition, "unsupported auth type for huawei observability")
	}
}

// PullAlarmRecords 按 scope 拉取 CES V2 告警记录；auth_type=none 走仅测试 fake，
// 真实凭据账号禁止降级到 fake，见 CES 拉取契约 §13.1。
func (a *Adapter) PullAlarmRecords(ctx context.Context, pctx domain.ProviderContext, q domain.AlarmPullQuery) (*domain.AlarmPullResult, error) {
	authType := integdomain.AuthType(strings.TrimSpace(pctx.Account.AuthType))
	switch authType {
	case integdomain.AuthNone:
		return pullFakeAlarmRecords(pctx, q)
	case integdomain.AuthAKSK:
		return a.pullAlarmRecordsReal(ctx, pctx, q)
	case integdomain.AuthAgency:
		return nil, apperr.Wrap(domain.ErrCapabilityUnsupported, apperr.CodeFailedPrecondition, "huawei alarm pull with agency auth is not implemented yet")
	default:
		return nil, apperr.New(apperr.CodeFailedPrecondition, "unsupported auth type for huawei alarm pull")
	}
}

func (a *Adapter) pullAlarmRecordsReal(ctx context.Context, pctx domain.ProviderContext, q domain.AlarmPullQuery) (*domain.AlarmPullResult, error) {
	if a == nil || a.credentials == nil || a.alarmPull == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei alarm pull adapter is not configured")
	}
	cred, err := a.credentials.ResolveAKSK(ctx, pctx.Account)
	if err != nil {
		return nil, err
	}
	result := &domain.AlarmPullResult{}
	for _, scope := range q.Scopes {
		if err := ctx.Err(); err != nil {
			result.Scopes = append(result.Scopes, domain.AlarmScopeResult{
				Region: scope.Region, ProjectID: scope.ProjectID, FailureCode: "ROUND_TIMEOUT",
			})
			continue
		}
		if !q.Deadline.IsZero() && time.Now().After(q.Deadline) {
			result.Scopes = append(result.Scopes, domain.AlarmScopeResult{
				Region: scope.Region, ProjectID: scope.ProjectID, FailureCode: "ROUND_TIMEOUT",
			})
			continue
		}
		cursor := q.Cursors[domain.AlarmScopeKey(scope.Region, scope.ProjectID)]
		page, err := a.alarmPull.PullScope(ctx, cred, scope, cursor, q.RoundCutoff, q.Deadline)
		if err != nil {
			code := "UPSTREAM_ERROR"
			if isTimeoutError(ctx, err) {
				code = "UPSTREAM_TIMEOUT"
			}
			logger.From(ctx).Warn("huawei ces alarm pull scope failed",
				logger.String("region", scope.Region),
				logger.String("project_id", scope.ProjectID),
				logger.String("reason", code),
			)
			result.Scopes = append(result.Scopes, domain.AlarmScopeResult{
				Region: scope.Region, ProjectID: scope.ProjectID, FailureCode: code,
			})
			continue
		}
		scopeResult := domain.AlarmScopeResult{
			Region: scope.Region, ProjectID: scope.ProjectID, Records: page.Records,
			WindowEnd: page.WindowEnd, Complete: page.Complete,
			FailureCode: page.FailureCode, FailureReason: page.FailureReason,
		}
		if !page.Complete && scopeResult.FailureCode == "" {
			scopeResult.FailureCode = "PAGE_INCOMPLETE"
		}
		result.Scopes = append(result.Scopes, scopeResult)
	}
	return result, nil
}

var (
	_ obsapp.ProviderEntry       = (*Adapter)(nil)
	_ obsapp.MetricQueryPort     = (*Adapter)(nil)
	_ obsapp.LogSearchPort       = (*Adapter)(nil)
	_ obsapp.TraceQueryPort      = (*Adapter)(nil)
	_ obsapp.TopologyQueryPort   = (*Adapter)(nil)
	_ obsapp.AssetDiscoveryPort  = (*Adapter)(nil)
	_ obsapp.CloudFullSyncPort   = (*Adapter)(nil)
	_ obsapp.AlertRuleQueryPort  = (*Adapter)(nil)
	_ obsapp.AlarmRecordPullPort = (*Adapter)(nil)
)
