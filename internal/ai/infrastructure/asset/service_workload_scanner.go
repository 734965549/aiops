package asset

import (
	"context"
	"strings"
	"sync"
	"time"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	"github.com/734965549/aiops/internal/observability/infrastructure/provider/signoz"
	"github.com/734965549/aiops/pkg/logger"
)

// ServiceWorkloadSigNozScanner 扫描启用 SigNoz 账号窗口内 service.name 与 k8s 工作负载资源属性的观测
// （证据完备性 P1-3）。日志与链路两个数据源都尝试，任一失败不阻断另一源；无凭证账号静默跳过。
//
// 窗口自适应：真实 SigNoz（203 实例）对宽窗口 groupBy 聚合以 500（ClickHouse resource bytes limit）
// 拒绝，因此按账号+数据源从请求窗口逐次减半重试（下限 10m），并缓存可用窗口；降级如实经
// EffectiveWindowSeconds 返回给探测调用方。
type ServiceWorkloadSigNozScanner struct {
	accounts integdomain.AccountRepository
	resolver *signoz.EndpointResolver
	client   *signoz.Client

	mu           sync.Mutex
	validWindows map[string]time.Duration
}

const serviceWorkloadScanFloorWindow = 10 * time.Minute

func NewServiceWorkloadSigNozScanner(accounts integdomain.AccountRepository, resolver *signoz.EndpointResolver) *ServiceWorkloadSigNozScanner {
	return &ServiceWorkloadSigNozScanner{
		accounts: accounts, resolver: resolver, client: signoz.NewClient(),
		validWindows: map[string]time.Duration{},
	}
}

var _ assetapp.ServiceWorkloadScanner = (*ServiceWorkloadSigNozScanner)(nil)

func (s *ServiceWorkloadSigNozScanner) ScanServiceWorkloads(ctx context.Context, window time.Duration) ([]assetdomain.ObservedServiceWorkload, error) {
	observations, _, err := s.ScanServiceWorkloadsWithStats(ctx, window)
	return observations, err
}

// ServiceWorkloadScanStats 扫描完整性统计（批次 G6）：
// 单账号/单数据源失败按降级跳过语义不阻断，但失败计数必须随观测一并返回，
// 否则下游（证据缺口探测）无法区分"扫描失败"与"确实无数据"。
type ServiceWorkloadScanStats struct {
	AccountsTotal    int // 启用中的 SigNoz 账号数
	AccountsResolved int // 端点解析成功的账号数
	AccountsFailed   int // 端点解析失败的账号数
	SourcesTotal     int // 数据源级扫描次数（账号 × logs/traces）
	SourcesFailed    int // 数据源级失败次数
	// EffectiveWindowSeconds 是实际成功扫描使用的最小窗口（宽窗口 500 自适应减半后），用于探测 detail 如实披露。
	EffectiveWindowSeconds int
}

func (s *ServiceWorkloadSigNozScanner) windowFor(cacheKey string, requested time.Duration) time.Duration {
	if requested <= 0 {
		requested = time.Hour
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cached, ok := s.validWindows[cacheKey]; ok && cached > 0 && cached < requested {
		return cached
	}
	return requested
}

func (s *ServiceWorkloadSigNozScanner) rememberWindow(cacheKey string, window time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.validWindows[cacheKey] = window
}

func (s *ServiceWorkloadSigNozScanner) scanDataSource(ctx context.Context, endpoint signoz.Endpoint, dataSource, cacheKey string, now time.Time, window time.Duration) ([]signoz.ServiceWorkloadObservation, time.Duration, error) {
	effective := s.windowFor(cacheKey, window)
	for {
		from, to := now.Add(-effective).UnixMilli(), now.UnixMilli()
		observations, err := s.client.ListServiceWorkloadObservations(ctx, endpoint, dataSource, from, to)
		if err == nil {
			s.rememberWindow(cacheKey, effective)
			return observations, effective, nil
		}
		if !signoz.IsServerSideQueryRangeError(err) || effective <= serviceWorkloadScanFloorWindow {
			return nil, effective, err
		}
		effective /= 2
		if effective < serviceWorkloadScanFloorWindow {
			effective = serviceWorkloadScanFloorWindow
		}
	}
}

// ScanServiceWorkloadsWithStats 与 ScanServiceWorkloads 同一扫描链路，额外返回完整性统计。
func (s *ServiceWorkloadSigNozScanner) ScanServiceWorkloadsWithStats(ctx context.Context, window time.Duration) ([]assetdomain.ObservedServiceWorkload, ServiceWorkloadScanStats, error) {
	stats := ServiceWorkloadScanStats{}
	if s == nil || s.accounts == nil || s.resolver == nil || s.client == nil {
		return nil, stats, nil
	}
	enabled := true
	accounts, err := s.accounts.List(ctx, integdomain.AccountFilter{Provider: string(integdomain.ProviderSigNoz), Enabled: &enabled, Limit: 20})
	if err != nil {
		return nil, stats, err
	}
	stats.AccountsTotal = len(accounts)
	now := time.Now().UTC()
	out := []assetdomain.ObservedServiceWorkload{}
	recordWindow := func(effective time.Duration) {
		seconds := int(effective.Seconds())
		if seconds <= 0 {
			return
		}
		if stats.EffectiveWindowSeconds == 0 || seconds < stats.EffectiveWindowSeconds {
			stats.EffectiveWindowSeconds = seconds
		}
	}
	for _, account := range accounts {
		endpoint, ok, resolveErr := s.resolver.Resolve(ctx, obsdomain.AccountSnapshot{
			AccountID: account.AccountID, Provider: string(account.Provider), CredentialRefID: account.CredentialRefID,
		})
		if resolveErr != nil || !ok {
			stats.AccountsFailed++
			continue
		}
		stats.AccountsResolved++
		for _, dataSource := range []string{"logs", "traces"} {
			stats.SourcesTotal++
			cacheKey := account.AccountID + "/" + dataSource
			observations, effective, scanErr := s.scanDataSource(ctx, endpoint, dataSource, cacheKey, now, window)
			if scanErr != nil {
				stats.SourcesFailed++
				logger.From(ctx).Warn("signoz service workload scan failed",
					logger.String("account_id", account.AccountID), logger.String("data_source", dataSource), logger.Error(scanErr))
				continue
			}
			if effective < window {
				logger.From(ctx).Warn("signoz service workload scan window degraded",
					logger.String("account_id", account.AccountID), logger.String("data_source", dataSource),
					logger.String("effective_window", effective.String()))
			}
			recordWindow(effective)
			for _, observation := range observations {
				out = append(out, assetdomain.ObservedServiceWorkload{
					AccountID: account.AccountID, ServiceName: strings.TrimSpace(observation.ServiceName),
					ClusterName: observation.ClusterName, Namespace: observation.Namespace,
					WorkloadKind: observation.WorkloadKind, WorkloadName: observation.WorkloadName, Count: observation.Count,
				})
			}
		}
	}
	return out, stats, nil
}
