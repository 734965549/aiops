package application

import (
	"context"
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
	ObservedAt    int64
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
		perAccountLimit = 200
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
	spans, err := port.QueryTraces(ctx, domain.ProviderContext{Account: acc}, domain.TraceQuery{
		AccountID: acc.AccountID, Provider: acc.Provider,
		From: from, To: to, Limit: limit,
		IncludeSpanAttributes: true,
	})
	if err != nil {
		return nil, err
	}
	// 过滤：db.system + server.address 双非空才构成依赖证据；
	// 无 server.address 的数据库 span（仅 db.system）无法定位目标实例，丢弃。
	matched := []domain.TraceSpan{}
	for _, span := range spans {
		if span.Attributes == nil {
			continue
		}
		if strings.TrimSpace(span.Attributes[domain.TraceAttrDBSystem]) == "" {
			continue
		}
		if strings.TrimSpace(span.Attributes[domain.TraceAttrServerAddr]) == "" {
			continue
		}
		matched = append(matched, span)
	}
	if len(matched) == 0 {
		return nil, nil
	}
	// 持久化扫描证据快照：只记坐标与计数摘要——span 数/服务数/窗口，
	// 不含 server.address 原文（决策 4 同口径安全边界）。
	services := map[string]bool{}
	for _, span := range matched {
		services[span.Service] = true
	}
	evidenceID := s.persistScanEvidence(ctx, acc.AccountID, from, to, len(spans), len(matched), len(services))
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "observability_query",
		ResourceID:   evidenceID,
		Action:       AuditTracesQuery,
		UserID:       "system-trace-scan",
		Payload: map[string]any{
			"account_id": acc.AccountID, "scan": "trace_dependency",
			"span_count": len(spans), "matched_count": len(matched), "evidence_id": evidenceID,
		},
	})
	out := make([]TraceDependencySpanObservation, 0, len(matched))
	for _, span := range matched {
		out = append(out, TraceDependencySpanObservation{
			AccountID:     acc.AccountID,
			ServiceName:   span.Service,
			DBSystem:      span.Attributes[domain.TraceAttrDBSystem],
			ServerAddress: span.Attributes[domain.TraceAttrServerAddr],
			ServerPort:    span.Attributes[domain.TraceAttrServerPort],
			DBName:        span.Attributes[domain.TraceAttrDBName],
			EvidenceID:    evidenceID,
			ObservedAt:    span.StartTime,
		})
	}
	return out, nil
}

// persistScanEvidence 持久化扫描批次证据；evidence repo 缺失时返回合成 ID 不阻断扫描
// （与 persistEvidence 同口径：证据存储不可用时观测仍可用于内存内候选评估）。
func (s *TraceScanService) persistScanEvidence(ctx context.Context, accountID string, from, to int64, spanCount, matchedCount, serviceCount int) string {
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
			"span_count": spanCount, "matched_count": matchedCount, "service_count": serviceCount,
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
