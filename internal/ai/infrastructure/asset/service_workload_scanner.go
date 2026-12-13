package asset

import (
	"context"
	"strings"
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
type ServiceWorkloadSigNozScanner struct {
	accounts integdomain.AccountRepository
	resolver *signoz.EndpointResolver
	client   *signoz.Client
}

func NewServiceWorkloadSigNozScanner(accounts integdomain.AccountRepository, resolver *signoz.EndpointResolver) *ServiceWorkloadSigNozScanner {
	return &ServiceWorkloadSigNozScanner{accounts: accounts, resolver: resolver, client: signoz.NewClient()}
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
	from, to := now.Add(-window).UnixMilli(), now.UnixMilli()
	out := []assetdomain.ObservedServiceWorkload{}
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
			observations, scanErr := s.client.ListServiceWorkloadObservations(ctx, endpoint, dataSource, from, to)
			if scanErr != nil {
				stats.SourcesFailed++
				logger.From(ctx).Warn("signoz service workload scan failed",
					logger.String("account_id", account.AccountID), logger.String("data_source", dataSource), logger.Error(scanErr))
				continue
			}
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
