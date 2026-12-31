package application

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/observability/domain"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

// TraceDependencySpanObservation 是一条 trace 依赖证据观测（批次 X5b，
// adr-cmdb-trust-provenance 步骤 6）：数据库类 span 的服务端坐标。
// 安全边界：ServerAddress 的 IP 只用于消费方内存内命中解析——
// 不得写入日志/Prompt/审计明文/证据摘要（决策 4 同口径）。
type TraceDependencySpanObservation struct {
	AccountID     string
	ServiceName   string
	DBSystem      string
	ServerAddress string
	ServerPort    string
	DBName        string
	EvidenceID    string
	// ObservedAt 是观测轮次时间（扫描窗口结束时刻，步骤 14.2 起）：
	// 自动确认规则按“至少 2 轮、间隔超过 1 小时”判定，需要轮次级时间而非 span 内时间。
	ObservedAt int64
	// Namespace / ClusterName 来自 span 的 k8s 资源属性（步骤 14.2），用于同名工作负载消歧。
	Namespace   string
	ClusterName string
	// CloudAccountIDs 来自 SigNoz 账号 extra_config.cloud_account_ids（步骤 14.2 断点 2）：
	// 目标端只在映射的云账号内匹配；空表示允许全部云账号中唯一命中才采用。
	CloudAccountIDs []string
}

// TraceAccountEnumerator 枚举启用且声明 traces 能力的账号（infrastructure 适配）。
type TraceAccountEnumerator interface {
	ListTraceAccounts(ctx context.Context) ([]domain.AccountSnapshot, error)
}

// TraceScanService 依赖证据扫描服务（批次 X5b）：周期扫描窗口内 db.system 非空 span。
// 独立于 AI 会话证据链——trace 本就无快照持久化先例，扫描语义最诚实：
// 每次账号扫描持久化一条证据快照（坐标+计数摘要，不含 IP），
// 观测经证据 ID 关联，回放可查扫描窗口与命中规模。
type TraceScanService struct {
	accounts  TraceAccountEnumerator
	providers ProviderRegistry
	evidence  domain.EvidenceRepository
	audit     AuditRecorder
}

func NewTraceScanService(
	accounts TraceAccountEnumerator,
	providers ProviderRegistry,
	evidence domain.EvidenceRepository,
	audit AuditRecorder,
) *TraceScanService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	return &TraceScanService{accounts: accounts, providers: providers, evidence: evidence, audit: audit}
}

// ScanOnce 执行一轮扫描：逐账号查询窗口内 span，过滤 db.system+server.address 非空者。
// 单账号失败不阻断其他账号（best-effort 采集口径与日志证据链一致）。
// 返回观测列表；server.address 原文不出现在任何持久化/日志路径。
func (s *TraceScanService) ScanOnce(ctx context.Context, windowSeconds int64, perAccountLimit int) ([]TraceDependencySpanObservation, error) {
	if s == nil || s.accounts == nil || s.providers == nil {
		return nil, nil
	}
	accounts, err := s.accounts.ListTraceAccounts(ctx)
	if err != nil {
		return nil, err
	}
	if windowSeconds <= 0 {
		windowSeconds = 900
	}
	if perAccountLimit <= 0 || perAccountLimit > maxTraceLimit {
		perAccountLimit = 500
	}
	now := time.Now().Unix()
	out := []TraceDependencySpanObservation{}
	for _, acc := range accounts {
		observations, scanErr := s.scanAccount(ctx, acc, now-windowSeconds, now, perAccountLimit)
		if scanErr != nil {
			logger.From(ctx).Warn("trace dependency scan account failed",
				logger.String("account_id", acc.AccountID), logger.Error(scanErr))
			continue
		}
		out = append(out, observations...)
	}
	return out, nil
}

// traceScanExcludedProviders 是不参与 trace 依赖扫描的 provider。
// 华为 APM 已弃用（适配器仅保留历史兼容且缺少 apm_business_id 会每轮报错），
// 依赖扫描统一走 SigNoz 等厂商中立 trace provider，避免周期性噪音误导覆盖度判断。
var traceScanExcludedProviders = map[string]bool{
	"huawei_cloud": true,
	"huawei":       true,
}

func isExcludedTraceScanProvider(provider string) bool {
	return traceScanExcludedProviders[strings.ToLower(strings.TrimSpace(provider))]
}

func (s *TraceScanService) scanAccount(ctx context.Context, acc domain.AccountSnapshot, from, to int64, limit int) ([]TraceDependencySpanObservation, error) {
	if isExcludedTraceScanProvider(acc.Provider) {
		logger.From(ctx).Debug("trace dependency scan skipped deprecated provider",
			logger.String("account_id", acc.AccountID), logger.String("provider", acc.Provider))
		return nil, nil
	}
	entry, err := s.providers.Get(acc.Provider)
	if err != nil {
		return nil, err
	}
	port, ok := entry.(TraceQueryPort)
	if !ok {
		return nil, nil // provider 不支持 trace 查询（如纯 metrics 后端）——静默跳过
	}
	query := domain.TraceQuery{
		AccountID: acc.AccountID, Provider: acc.Provider,
		From: from, To: to, Limit: limit,
		IncludeSpanAttributes: true,
	}
	// 步骤 14.2 断点 3：支持服务端 db.system 过滤的 provider 走专用查询，避免先取最新 N 条再丢弃非 DB span。
	var spans []domain.TraceSpan
	if dbPort, ok := entry.(DBTraceQueryPort); ok {
		spans, err = dbPort.QueryDBTraces(ctx, domain.ProviderContext{Account: acc}, query)
	} else {
		spans, err = port.QueryTraces(ctx, domain.ProviderContext{Account: acc}, query)
	}
	if err != nil {
		return nil, err
	}
	// 过滤：db.system + 任一地址字段非空才构成依赖证据；无地址的数据库 span 无法定位目标实例，丢弃。
	// 地址不再只认 server.address：按 server.address → net.peer.name → net.peer.ip → peer.address 回退。
	matched := []domain.TraceSpan{}
	for _, span := range spans {
		if span.Attributes == nil {
			continue
		}
		if strings.TrimSpace(span.Attributes[domain.TraceAttrDBSystem]) == "" {
			continue
		}
		if strings.TrimSpace(domain.TraceServerAddress(span.Attributes)) == "" {
			continue
		}
		matched = append(matched, span)
	}
	if len(matched) == 0 {
		return nil, nil
	}
	// 按“服务 + 地址 + 命名空间 + 集群”汇总：同一关系每轮只产生一条观测，
	// 避免 busy 服务刷满候选证据引用与审计/持久化噪音。
	type traceDBPairKey struct {
		service, address, namespace, cluster string
	}
	type traceDBPairValue struct {
		dbSystem, serverPort, dbName string
	}
	pairs := map[traceDBPairKey]*traceDBPairValue{}
	order := make([]traceDBPairKey, 0)
	services := map[string]bool{}
	for _, span := range matched {
		services[span.Service] = true
		key := traceDBPairKey{
			service:   strings.TrimSpace(span.Service),
			address:   strings.TrimSpace(domain.TraceServerAddress(span.Attributes)),
			namespace: strings.TrimSpace(span.Attributes[domain.TraceAttrK8sNamespace]),
			cluster:   strings.TrimSpace(span.Attributes[domain.TraceAttrK8sCluster]),
		}
		value, ok := pairs[key]
		if !ok {
			value = &traceDBPairValue{}
			pairs[key] = value
			order = append(order, key)
		}
		if value.dbSystem == "" {
			value.dbSystem = strings.TrimSpace(span.Attributes[domain.TraceAttrDBSystem])
		}
		if value.serverPort == "" {
			value.serverPort = strings.TrimSpace(span.Attributes[domain.TraceAttrServerPort])
		}
		if value.dbName == "" {
			value.dbName = strings.TrimSpace(span.Attributes[domain.TraceAttrDBName])
		}
	}
	// 持久化扫描证据快照：只记坐标与计数摘要——span 数/服务数/关系对数/窗口，
	// 不含 server.address 原文（决策 4 同口径安全边界）。
	evidenceID := s.persistScanEvidence(ctx, acc.AccountID, from, to, len(spans), len(matched), len(services), len(order))
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "observability_query",
		ResourceID:   evidenceID,
		Action:       AuditTracesQuery,
		UserID:       "system-trace-scan",
		Payload: map[string]any{
			"account_id": acc.AccountID, "scan": "trace_dependency",
			"span_count": len(spans), "matched_count": len(matched), "pair_count": len(order), "evidence_id": evidenceID,
		},
	})
	cloudAccountIDs := traceCloudAccountIDs(acc.ExtraConfig)
	out := make([]TraceDependencySpanObservation, 0, len(order))
	for _, key := range order {
		value := pairs[key]
		out = append(out, TraceDependencySpanObservation{
			AccountID:       acc.AccountID,
			ServiceName:     key.service,
			DBSystem:        value.dbSystem,
			ServerAddress:   key.address,
			ServerPort:      value.serverPort,
			DBName:          value.dbName,
			EvidenceID:      evidenceID,
			ObservedAt:      to,
			Namespace:       key.namespace,
			ClusterName:     key.cluster,
			CloudAccountIDs: cloudAccountIDs,
		})
	}
	return out, nil
}

// traceCloudAccountIDs 解析 SigNoz 账号 extra_config 中映射的云账号 ID（步骤 14.2 断点 2）。
// 兼容 cloud_account_ids: ["acc-1","acc-2"] / "acc-1,acc-2" 与 cloud_account_id: "acc-1" 三种写法；
// 非法 JSON 或缺失返回空（消费方按“全部云账号唯一命中才采用”保守处理，不阻断扫描）。
func traceCloudAccountIDs(extraConfig []byte) []string {
	if len(extraConfig) == 0 {
		return nil
	}
	var raw map[string]any
	if err := json.Unmarshal(extraConfig, &raw); err != nil {
		return nil
	}
	values := []string{}
	appendValue := func(value any) {
		switch typed := value.(type) {
		case string:
			for _, part := range strings.Split(typed, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					values = append(values, trimmed)
				}
			}
		case []any:
			for _, item := range typed {
				if s, ok := item.(string); ok {
					if trimmed := strings.TrimSpace(s); trimmed != "" {
						values = append(values, trimmed)
					}
				}
			}
		}
	}
	if value, ok := raw["cloud_account_ids"]; ok {
		appendValue(value)
	}
	if value, ok := raw["cloud_account_id"]; ok {
		appendValue(value)
	}
	if len(values) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// persistScanEvidence 持久化扫描批次证据；evidence repo 缺失时返回合成 ID 不阻断扫描
// （与 persistEvidence 同口径：证据存储不可用时观测仍可用于内存内候选评估）。
func (s *TraceScanService) persistScanEvidence(ctx context.Context, accountID string, from, to int64, spanCount, matchedCount, serviceCount, pairCount int) string {
	evidenceID := "ev-" + uuid.NewString()
	if s.evidence == nil {
		return evidenceID
	}
	ref := &domain.EvidenceRef{
		EvidenceID: evidenceID, AccountID: accountID,
		EvidenceType: "traces", QueryType: "trace_dependency_scan",
		QueryHash: scanQueryHash(accountID, from, to),
		Summary: map[string]any{
			"scan": "trace_dependency", "from": from, "to": to,
			"span_count": spanCount, "matched_count": matchedCount, "service_count": serviceCount, "pair_count": pairCount,
		},
		Status: "ok",
	}
	if err := s.evidence.Create(ctx, ref); err != nil {
		logger.From(ctx).Warn("persist trace scan evidence failed", logger.String("account_id", accountID), logger.Error(err))
	}
	return evidenceID
}

func scanQueryHash(accountID string, from, to int64) string {
	h, err := HashQuery(struct {
		AccountID string `json:"account_id"`
		Scan      string `json:"scan"`
		From      int64  `json:"from"`
		To        int64  `json:"to"`
	}{AccountID: accountID, Scan: "trace_dependency", From: from, To: to})
	if err != nil {
		return ""
	}
	return h
}
