package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sort"
	"strings"

	integdomain "github.com/734965549/aiops/internal/integration/domain"
	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	httpx "github.com/734965549/aiops/pkg/transport/http"
	"github.com/google/uuid"
)

const (
	maxMetricWindowSec     = 7 * 24 * 3600 // 7d
	maxMetricLongWindowSec = 30 * 24 * 3600
	// metricLongWindowMinPeriodSec 是 >7 天窗口的最小聚合粒度；
	// 30 天 × 1 小时 = 720 点，仍在 1440 点上限内（CES 支持 3600 粒度）。
	metricLongWindowMinPeriodSec = 3600
	minMetricPeriodSec           = 10
	defaultMetricPeriod          = 60
	maxMetricPoints              = 1440
	defaultLogLimit              = 100
	maxLogLimit                  = 500
	defaultTraceLimit            = 50
	maxTraceLimit                = 1000
	defaultAssetLimit            = 100
	maxAssetLimit                = 500
	defaultAlertLimit            = 100
	maxAlertLimit                = 500
)

// QueryService 统一编排观测查询：账号解析 -> 能力校验 -> Provider Port -> 证据引用 -> 审计。
//
// Service 只依赖 application Port，华为云、SigNoz、Prometheus 等差异留在 infrastructure adapter。
type QueryService struct {
	accounts  IntegrationAccountPort
	providers ProviderRegistry
	evidence  domain.EvidenceRepository
	audit     AuditRecorder
}

func NewQueryService(
	accounts IntegrationAccountPort,
	providers ProviderRegistry,
	evidence domain.EvidenceRepository,
	audit AuditRecorder,
) *QueryService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	return &QueryService{accounts: accounts, providers: providers, evidence: evidence, audit: audit}
}

func (s *QueryService) QueryMetrics(ctx context.Context, actor Actor, q domain.MetricQuery) (*MetricQueryResult, error) {
	normalized, err := normalizeMetricQuery(q)
	if err != nil {
		return nil, err
	}
	q = normalized
	pctx, entry, err := s.resolveEntry(ctx, q.AccountID, q.Provider, integdomain.CapabilityMetrics)
	if err != nil {
		return nil, err
	}
	q.AccountID = pctx.Account.AccountID
	q.Provider = pctx.Account.Provider
	port, ok := entry.(MetricQueryPort)
	if !ok {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "provider does not support metrics")
	}
	series, err := port.QueryMetrics(ctx, pctx, q)
	if err != nil {
		return nil, wrapProviderError(err, "query metrics failed")
	}
	q = effectiveMetricQuery(q, series)
	evidenceID, err := s.persistEvidence(ctx, q.AccountID, "metrics", q, map[string]any{
		"metric": q.Metric, "namespace": q.Namespace, "series_count": len(series),
	})
	if err != nil {
		return nil, err
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "observability_query",
		ResourceID:   evidenceID,
		Action:       AuditMetricsQuery,
		UserID:       actor.UserID,
		Payload: map[string]any{
			"account_id": q.AccountID, "provider": q.Provider, "metric": q.Metric,
			"namespace": q.Namespace, "series_count": len(series), "evidence_id": evidenceID,
		},
	})
	return &MetricQueryResult{
		Series: series, EvidenceID: evidenceID, Query: q, TraceID: httpx.TraceIDFromCtx(ctx),
	}, nil
}

func (s *QueryService) SearchLogs(ctx context.Context, actor Actor, q domain.LogQuery) (*LogSearchResult, error) {
	normalized, err := normalizeLogQuery(q)
	if err != nil {
		return nil, err
	}
	q = normalized
	pctx, entry, err := s.resolveEntry(ctx, q.AccountID, q.Provider, integdomain.CapabilityLogs)
	if err != nil {
		return nil, err
	}
	q.AccountID = pctx.Account.AccountID
	q.Provider = pctx.Account.Provider
	port, ok := entry.(LogSearchPort)
	if !ok {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "provider does not support logs")
	}
	entries, err := port.SearchLogs(ctx, pctx, q)
	if err != nil {
		return nil, wrapProviderError(err, "search logs failed")
	}
	evidenceID, err := s.persistEvidence(ctx, q.AccountID, "logs", q, map[string]any{
		"service": q.Service, "entry_count": len(entries),
		"keyword": keywordEvidenceSummary(q.Keyword),
	})
	if err != nil {
		return nil, err
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "observability_query",
		ResourceID:   evidenceID,
		Action:       AuditLogsSearch,
		UserID:       actor.UserID,
		Payload: map[string]any{
			"account_id": q.AccountID, "provider": q.Provider, "service": q.Service,
			"entry_count": len(entries), "evidence_id": evidenceID,
		},
	})
	return &LogSearchResult{Entries: entries, EvidenceID: evidenceID}, nil
}

func (s *QueryService) QueryTraces(ctx context.Context, actor Actor, q domain.TraceQuery) (*TraceQueryResult, error) {
	normalized, err := normalizeTraceQuery(q)
	if err != nil {
		return nil, err
	}
	q = normalized
	pctx, entry, err := s.resolveEntry(ctx, q.AccountID, q.Provider, integdomain.CapabilityTraces)
	if err != nil {
		return nil, err
	}
	q.AccountID = pctx.Account.AccountID
	q.Provider = pctx.Account.Provider
	port, ok := entry.(TraceQueryPort)
	if !ok {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "provider does not support traces")
	}
	spans, err := port.QueryTraces(ctx, pctx, q)
	if err != nil {
		return nil, wrapProviderError(err, "query traces failed")
	}
	evidenceID, err := s.persistEvidence(ctx, q.AccountID, "traces", q, map[string]any{
		"service": q.Service, "operation": q.Operation, "span_count": len(spans),
	})
	if err != nil {
		return nil, err
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "observability_query",
		ResourceID:   evidenceID,
		Action:       AuditTracesQuery,
		UserID:       actor.UserID,
		Payload: map[string]any{
			"account_id": q.AccountID, "provider": q.Provider, "service": q.Service,
			"span_count": len(spans), "evidence_id": evidenceID,
		},
	})
	return &TraceQueryResult{Spans: spans, EvidenceID: evidenceID}, nil
}

func (s *QueryService) QueryTopology(ctx context.Context, actor Actor, q domain.TopologyQuery) (*TopologyQueryResult, error) {
	normalized, err := normalizeTopologyQuery(q)
	if err != nil {
		return nil, err
	}
	q = normalized
	pctx, entry, err := s.resolveEntry(ctx, q.AccountID, q.Provider, integdomain.CapabilityTopology)
	if err != nil {
		return nil, err
	}
	q.AccountID = pctx.Account.AccountID
	q.Provider = pctx.Account.Provider
	port, ok := entry.(TopologyQueryPort)
	if !ok {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "provider does not support topology")
	}
	topology, err := port.QueryTopology(ctx, pctx, q)
	if err != nil {
		return nil, wrapProviderError(err, "query topology failed")
	}
	if topology == nil {
		topology = &domain.TopologySnapshot{}
	}
	evidenceID, err := s.persistEvidence(ctx, q.AccountID, "topology", q, map[string]any{
		"application_id": q.ApplicationID, "node_count": len(topology.Nodes), "edge_count": len(topology.Edges),
	})
	if err != nil {
		return nil, err
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "observability_query",
		ResourceID:   evidenceID,
		Action:       AuditTopologyGet,
		UserID:       actor.UserID,
		Payload: map[string]any{
			"account_id": q.AccountID, "provider": q.Provider, "application_id": q.ApplicationID,
			"node_count": len(topology.Nodes), "edge_count": len(topology.Edges), "evidence_id": evidenceID,
		},
	})
	return &TopologyQueryResult{Topology: *topology, EvidenceID: evidenceID}, nil
}

func (s *QueryService) ListResources(ctx context.Context, actor Actor, q domain.AssetDiscoveryQuery) (*AssetDiscoveryResult, error) {
	normalized, err := normalizeAssetQuery(q)
	if err != nil {
		return nil, err
	}
	q = normalized
	pctx, entry, err := s.resolveEntry(ctx, q.AccountID, q.Provider, integdomain.CapabilityAssets)
	if err != nil {
		return nil, err
	}
	q.AccountID = pctx.Account.AccountID
	q.Provider = pctx.Account.Provider
	port, ok := entry.(AssetDiscoveryPort)
	if !ok {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "provider does not support asset discovery")
	}
	resources, hasMore, err := port.ListResources(ctx, pctx, q)
	if err != nil {
		return nil, wrapProviderError(err, "list resources failed")
	}
	evidenceID, err := s.persistEvidence(ctx, q.AccountID, "assets", q, map[string]any{
		"resource_type": q.ResourceType, "resource_count": len(resources),
	})
	if err != nil {
		return nil, err
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "observability_query",
		ResourceID:   evidenceID,
		Action:       AuditResourcesList,
		UserID:       actor.UserID,
		Payload: map[string]any{
			"account_id": q.AccountID, "provider": q.Provider,
			"resource_count": len(resources), "evidence_id": evidenceID,
		},
	})
	return &AssetDiscoveryResult{Resources: resources, EvidenceID: evidenceID, HasMore: hasMore}, nil
}

// ListAllResources 执行云资源全量同步发现，专供 Asset Sync 使用，不受交互查询 limit<=500 限制，
// 见 ops/huawei-ces-sync-contract.md §7.2。复用 resolveEntry 做能力校验，保留 evidence 与审计。
func (s *QueryService) ListAllResources(ctx context.Context, actor Actor, q AssetFullSyncQuery) (*AssetFullSyncResult, error) {
	return s.ListAllResourcesDiscovery(ctx, actor, q)
}

// ListAllResourcesDiscovery 仅负责第一阶段：发现并返回基础资产。
// hybrid 模式下原生 API 增强已拆分为独立第二阶段 EnrichAllResources，由 Asset 层在基础资源落库后调用，
// 保证“增强失败不影响基础入库”。本阶段返回的资源只含 CES 基础 labels。
func (s *QueryService) ListAllResourcesDiscovery(ctx context.Context, actor Actor, q AssetFullSyncQuery) (*AssetFullSyncResult, error) {
	if s == nil || s.accounts == nil || s.providers == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "observability query service is not enabled")
	}
	q.AccountID = strings.TrimSpace(q.AccountID)
	q.Provider = strings.TrimSpace(q.Provider)
	q.Region = strings.TrimSpace(q.Region)
	if q.AccountID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "account_id is required")
	}
	if q.MaxResources <= 0 {
		q.MaxResources = 20000
	}
	pctx, entry, err := s.resolveFullSyncEntry(ctx, q)
	if err != nil {
		return nil, err
	}
	q.AccountID = pctx.Account.AccountID
	q.Provider = pctx.Account.Provider
	port, ok := entry.(CloudFullSyncPort)
	if !ok {
		return nil, apperr.Wrap(domain.ErrCapabilityUnsupported, apperr.CodeFailedPrecondition, "provider does not support full sync")
	}
	resources, summary, err := port.ListAllResources(ctx, pctx, q)
	if err != nil {
		return nil, wrapProviderError(err, "list all resources failed")
	}
	evidenceID, err := s.persistEvidence(ctx, q.AccountID, "assets_full_sync", q, map[string]any{
		"region": q.Region, "resource_count": len(resources),
	})
	if err != nil {
		return nil, err
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "observability_query",
		ResourceID:   evidenceID,
		Action:       AuditResourcesList,
		UserID:       actor.UserID,
		Payload: map[string]any{
			"account_id": q.AccountID, "provider": q.Provider, "region": q.Region,
			"resource_count": len(resources), "evidence_id": evidenceID,
		},
	})
	result := &AssetFullSyncResult{Resources: resources, EvidenceID: evidenceID}
	if summary != nil {
		result.Summary = *summary
	}
	return result, nil
}

// EnrichAllResources 对应 CloudEnrichmentPort 的第二阶段独立增强入口，由 Asset 层在基础资源落库后调用。
// 见 huawei adapter.go EnrichAllResources / ops/huawei-ces-sync-contract.md §8.2。
func (s *QueryService) EnrichAllResources(ctx context.Context, actor Actor, q AssetFullSyncQuery, resources []domain.CloudResource) (*AssetFullSyncEnrichmentResult, error) {
	if len(resources) == 0 {
		return &AssetFullSyncEnrichmentResult{}, nil
	}
	pctx, entry, err := s.resolveFullSyncEntry(ctx, q)
	if err != nil {
		return nil, err
	}
	q.AccountID = pctx.Account.AccountID
	q.Provider = pctx.Account.Provider
	// 批次 X9：增强端口签名携带 q 而非 pctx，账号快照必须回填——
	// huawei adapter 凭 q.Account 解析凭证/项目/区域，缺失时增强阶段必败（活体验收发现）。
	q.Account = &pctx.Account
	port, ok := entry.(CloudEnrichmentPort)
	if !ok {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "provider does not support full sync enrichment")
	}
	return port.EnrichAllResources(ctx, actor, q, resources)
}

func (s *QueryService) ListAlertRules(ctx context.Context, actor Actor, q domain.AlertRuleQuery) (*AlertRuleQueryResult, error) {
	normalized, err := normalizeAlertQuery(q)
	if err != nil {
		return nil, err
	}
	q = normalized
	pctx, entry, err := s.resolveEntry(ctx, q.AccountID, q.Provider, integdomain.CapabilityAlerts)
	if err != nil {
		return nil, err
	}
	q.AccountID = pctx.Account.AccountID
	q.Provider = pctx.Account.Provider
	port, ok := entry.(AlertRuleQueryPort)
	if !ok {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "provider does not support alert rules")
	}
	rules, err := port.ListAlertRules(ctx, pctx, q)
	if err != nil {
		return nil, wrapProviderError(err, "list alert rules failed")
	}
	evidenceID, err := s.persistEvidence(ctx, q.AccountID, "alerts", q, map[string]any{
		"namespace": q.Namespace, "rule_count": len(rules),
	})
	if err != nil {
		return nil, err
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "observability_query",
		ResourceID:   evidenceID,
		Action:       AuditAlertsList,
		UserID:       actor.UserID,
		Payload: map[string]any{
			"account_id": q.AccountID, "provider": q.Provider,
			"rule_count": len(rules), "evidence_id": evidenceID,
		},
	})
	return &AlertRuleQueryResult{Rules: rules, EvidenceID: evidenceID}, nil
}

func (s *QueryService) resolveEntry(ctx context.Context, accountID, provider string, cap integdomain.Capability) (domain.ProviderContext, ProviderEntry, error) {
	if s == nil || s.accounts == nil || s.providers == nil {
		return domain.ProviderContext{}, nil, apperr.New(apperr.CodeUnavailable, "observability query service is not enabled")
	}
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return domain.ProviderContext{}, nil, apperr.New(apperr.CodeInvalidArgument, "account_id is required")
	}
	acc, err := s.accounts.ResolveAccount(ctx, accountID)
	if err != nil {
		return domain.ProviderContext{}, nil, wrapAccountError(err)
	}
	if acc == nil {
		return domain.ProviderContext{}, nil, apperr.New(apperr.CodeNotFound, "integration account not found")
	}
	wantProvider := strings.TrimSpace(provider)
	if wantProvider == "" {
		wantProvider = acc.Provider
	}
	if wantProvider != acc.Provider {
		return domain.ProviderContext{}, nil, apperr.New(apperr.CodeInvalidArgument, "provider mismatch with account")
	}
	if !hasCapability(acc.Capabilities, string(cap)) {
		return domain.ProviderContext{}, nil, apperr.New(apperr.CodeFailedPrecondition, "account does not support requested capability")
	}
	entry, err := s.providers.Get(wantProvider)
	if err != nil {
		return domain.ProviderContext{}, nil, err
	}
	return domain.ProviderContext{Account: *acc}, entry, nil
}

// resolveFullSyncEntry 为全量同步解析 ProviderContext 与 ProviderEntry。
// 当 q.Account 非 nil（TriggerSync 冻结的配置快照）时，直接用它构造 ProviderContext，
// 跳过 s.accounts.ResolveAccount 的 DB 重读，保证整个同步批次使用同一套配置，
// 避免同步窗口内修改 sync_mode/resource_group/project_id 导致同批次混用多套配置，见 ops/huawei-ces-sync-contract.md §13.2。
// 仍做能力校验与 provider 查找，确保冻结快照满足 assets 能力且 provider 已注册。
// q.Account 为 nil 时回退 resolveEntry，保持交互式/旧调用方行为不变。
func (s *QueryService) resolveFullSyncEntry(ctx context.Context, q AssetFullSyncQuery) (domain.ProviderContext, ProviderEntry, error) {
	if q.Account != nil {
		acc := *q.Account
		wantProvider := strings.TrimSpace(q.Provider)
		if wantProvider == "" {
			wantProvider = acc.Provider
		}
		if wantProvider != acc.Provider {
			return domain.ProviderContext{}, nil, apperr.New(apperr.CodeInvalidArgument, "provider mismatch with account")
		}
		if !hasCapability(acc.Capabilities, string(integdomain.CapabilityAssets)) {
			return domain.ProviderContext{}, nil, apperr.New(apperr.CodeFailedPrecondition, "account does not support requested capability")
		}
		entry, err := s.providers.Get(wantProvider)
		if err != nil {
			return domain.ProviderContext{}, nil, err
		}
		acc.Provider = wantProvider
		return domain.ProviderContext{Account: acc}, entry, nil
	}
	return s.resolveEntry(ctx, q.AccountID, q.Provider, integdomain.CapabilityAssets)
}

func (s *QueryService) persistEvidence(ctx context.Context, accountID, queryType string, query any, summary map[string]any) (string, error) {
	evidenceID := "ev-" + uuid.NewString()
	if s.evidence == nil {
		return evidenceID, nil
	}
	hash, err := HashQuery(query)
	if err != nil {
		return "", apperr.Wrap(err, apperr.CodeInternal, "hash query failed")
	}
	ref := &domain.EvidenceRef{
		EvidenceID: evidenceID, AccountID: accountID, EvidenceType: queryType,
		QueryType: queryType, QueryHash: hash, Summary: summary, Status: "ok",
	}
	if metricQuery, ok := query.(domain.MetricQuery); ok {
		enrichMetricEvidenceRef(ctx, ref, metricQuery)
	}
	if err := s.evidence.Create(ctx, ref); err != nil {
		return "", apperr.Wrap(err, apperr.CodeInternal, "persist evidence failed")
	}
	return evidenceID, nil
}

func normalizeMetricQuery(q domain.MetricQuery) (domain.MetricQuery, error) {
	q.AccountID = strings.TrimSpace(q.AccountID)
	q.Provider = strings.TrimSpace(q.Provider)
	q.Region = strings.TrimSpace(q.Region)
	q.ProjectID = strings.TrimSpace(q.ProjectID)
	q.Namespace = strings.TrimSpace(q.Namespace)
	q.Metric = strings.TrimSpace(q.Metric)
	q.Aggregator = strings.TrimSpace(q.Aggregator)
	q.Dimensions = normalizeStringMap(q.Dimensions)
	if strings.TrimSpace(q.Metric) == "" {
		return domain.MetricQuery{}, apperr.New(apperr.CodeInvalidArgument, "metric is required")
	}
	if q.From <= 0 || q.To <= 0 || q.From >= q.To {
		return domain.MetricQuery{}, apperr.New(apperr.CodeInvalidArgument, "invalid time range")
	}
	period := q.Period
	if period <= 0 {
		period = defaultMetricPeriod
	}
	if period < minMetricPeriodSec {
		return domain.MetricQuery{}, apperr.New(apperr.CodeInvalidArgument, "period below minimum 10 seconds")
	}
	window := q.To - q.From
	if window > maxMetricWindowSec {
		if !q.AllowLongWindow {
			return domain.MetricQuery{}, apperr.New(apperr.CodeInvalidArgument, "time range exceeds maximum 7 days")
		}
		if period < metricLongWindowMinPeriodSec {
			return domain.MetricQuery{}, apperr.New(apperr.CodeInvalidArgument, "time range exceeds 7 days; period must be at least 3600")
		}
		if window > maxMetricLongWindowSec {
			return domain.MetricQuery{}, apperr.New(apperr.CodeInvalidArgument, "time range exceeds maximum 30 days")
		}
	}
	points := window/int64(period) + 1
	if points > maxMetricPoints {
		return domain.MetricQuery{}, apperr.New(apperr.CodeInvalidArgument, "too many data points; narrow time range or increase period")
	}
	q.Period = period
	return q, nil
}

func validateMetricQuery(q domain.MetricQuery) error {
	_, err := normalizeMetricQuery(q)
	return err
}

func normalizeLogQuery(q domain.LogQuery) (domain.LogQuery, error) {
	q.AccountID = strings.TrimSpace(q.AccountID)
	q.Provider = strings.TrimSpace(q.Provider)
	q.Service = strings.TrimSpace(q.Service)
	q.ResourceID = strings.TrimSpace(q.ResourceID)
	q.Keyword = strings.TrimSpace(q.Keyword)
	q.TraceID = strings.TrimSpace(q.TraceID)
	q.MinSeverity = strings.ToUpper(strings.TrimSpace(q.MinSeverity))
	q.ResourceAttributes = normalizeLogResourceAttributes(q.ResourceAttributes)
	if q.From <= 0 || q.To <= 0 || q.From >= q.To {
		return domain.LogQuery{}, apperr.New(apperr.CodeInvalidArgument, "invalid time range")
	}
	if q.Limit <= 0 {
		q.Limit = defaultLogLimit
	}
	if q.Limit > maxLogLimit {
		return domain.LogQuery{}, apperr.New(apperr.CodeInvalidArgument, "limit exceeds maximum 500")
	}
	return q, nil
}

func normalizeTraceQuery(q domain.TraceQuery) (domain.TraceQuery, error) {
	q.AccountID = strings.TrimSpace(q.AccountID)
	q.Provider = strings.TrimSpace(q.Provider)
	q.Service = strings.TrimSpace(q.Service)
	q.Operation = strings.TrimSpace(q.Operation)
	q.TraceID = strings.TrimSpace(q.TraceID)
	q.ResourceAttributes = normalizeLogResourceAttributes(q.ResourceAttributes)
	if q.From <= 0 || q.To <= 0 || q.From >= q.To {
		return domain.TraceQuery{}, apperr.New(apperr.CodeInvalidArgument, "invalid time range")
	}
	if q.Limit <= 0 {
		q.Limit = defaultTraceLimit
	}
	if q.Limit > maxTraceLimit {
		return domain.TraceQuery{}, apperr.New(apperr.CodeInvalidArgument, "limit exceeds maximum 1000")
	}
	return q, nil
}

func normalizeAssetQuery(q domain.AssetDiscoveryQuery) (domain.AssetDiscoveryQuery, error) {
	q.AccountID = strings.TrimSpace(q.AccountID)
	q.Provider = strings.TrimSpace(q.Provider)
	q.Region = strings.TrimSpace(q.Region)
	q.ResourceType = strings.TrimSpace(q.ResourceType)
	q.Keyword = strings.TrimSpace(q.Keyword)
	if q.Limit <= 0 {
		q.Limit = defaultAssetLimit
	}
	if q.Limit > maxAssetLimit {
		return domain.AssetDiscoveryQuery{}, apperr.New(apperr.CodeInvalidArgument, "limit exceeds maximum 500")
	}
	return q, nil
}

func normalizeAlertQuery(q domain.AlertRuleQuery) (domain.AlertRuleQuery, error) {
	q.AccountID = strings.TrimSpace(q.AccountID)
	q.Provider = strings.TrimSpace(q.Provider)
	q.Region = strings.TrimSpace(q.Region)
	q.Namespace = strings.TrimSpace(q.Namespace)
	q.Keyword = strings.TrimSpace(q.Keyword)
	if q.Limit <= 0 {
		q.Limit = defaultAlertLimit
	}
	if q.Limit > maxAlertLimit {
		return domain.AlertRuleQuery{}, apperr.New(apperr.CodeInvalidArgument, "limit exceeds maximum 500")
	}
	return q, nil
}

func normalizeTopologyQuery(q domain.TopologyQuery) (domain.TopologyQuery, error) {
	q.AccountID = strings.TrimSpace(q.AccountID)
	q.Provider = strings.TrimSpace(q.Provider)
	q.ApplicationID = strings.TrimSpace(q.ApplicationID)
	if q.From <= 0 || q.To <= 0 || q.From >= q.To {
		return domain.TopologyQuery{}, apperr.New(apperr.CodeInvalidArgument, "invalid time range")
	}
	return q, nil
}

func normalizeStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		if key == "" || val == "" {
			continue
		}
		out[key] = val
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func hasCapability(caps []string, want string) bool {
	for _, c := range caps {
		if c == want {
			return true
		}
	}
	return false
}

func keywordEvidenceSummary(keyword string) map[string]any {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return map[string]any{"has_keyword": false, "keyword_len": 0}
	}
	sum := sha256.Sum256([]byte(keyword))
	return map[string]any{
		"has_keyword":  true,
		"keyword_len":  len([]rune(keyword)),
		"keyword_hash": hex.EncodeToString(sum[:]),
	}
}

func wrapAccountError(err error) error {
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return ae
	}
	return apperr.MapSentinels(err, "resolve integration account failed",
		apperr.Sentinel{Err: integdomain.ErrNotFound, Code: apperr.CodeNotFound},
		apperr.Sentinel{Err: integdomain.ErrAccountDisabled, Code: apperr.CodeFailedPrecondition},
	)
}

func wrapProviderError(err error, op string) error {
	if err == nil {
		return nil
	}
	var ae *apperr.Error
	if errors.As(err, &ae) && ae.Code != apperr.CodeInternal {
		return ae
	}
	mapped := apperr.MapSentinels(err, op,
		apperr.Sentinel{Err: domain.ErrInvalidArgument, Code: apperr.CodeInvalidArgument},
		apperr.Sentinel{Err: domain.ErrNotFound, Code: apperr.CodeNotFound},
		apperr.Sentinel{Err: domain.ErrCapabilityUnsupported, Code: apperr.CodeFailedPrecondition},
		apperr.Sentinel{Err: domain.ErrUnsupportedProvider, Code: apperr.CodeFailedPrecondition},
		apperr.Sentinel{Err: domain.ErrProviderUnavailable, Code: apperr.CodeUnavailable},
	)
	if ae := apperr.FromError(mapped); ae.Code != apperr.CodeInternal {
		return mapped
	}
	return apperr.Wrap(err, apperr.CodeInternal, op)
}

// 日志资源属性过滤的规格上限（证据完备性 P1-4）：键/值数量与长度封顶，空键值丢弃，
// 防止采集编排构造出放大型查询；超出上限的键按排序后的确定性顺序截断。
const (
	maxLogResourceAttributes     = 6
	maxLogResourceAttributeKey   = 128
	maxLogResourceAttributeValue = 256
)

func normalizeLogResourceAttributes(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	cleaned := map[string]string{}
	for key, value := range in {
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if key == "" || value == "" || len(key) > maxLogResourceAttributeKey || len(value) > maxLogResourceAttributeValue {
			continue
		}
		cleaned[key] = value
	}
	if len(cleaned) == 0 {
		return nil
	}
	if len(cleaned) <= maxLogResourceAttributes {
		return cleaned
	}
	keys := make([]string, 0, len(cleaned))
	for key := range cleaned {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make(map[string]string, maxLogResourceAttributes)
	for _, key := range keys[:maxLogResourceAttributes] {
		out[key] = cleaned[key]
	}
	return out
}
