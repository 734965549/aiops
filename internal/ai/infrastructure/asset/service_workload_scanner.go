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
	if s == nil || s.accounts == nil || s.resolver == nil || s.client == nil {
		return nil, nil
	}
	enabled := true
	accounts, err := s.accounts.List(ctx, integdomain.AccountFilter{Provider: string(integdomain.ProviderSigNoz), Enabled: &enabled, Limit: 20})
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	from, to := now.Add(-window).UnixMilli(), now.UnixMilli()
	out := []assetdomain.ObservedServiceWorkload{}
	for _, account := range accounts {
		endpoint, ok, resolveErr := s.resolver.Resolve(ctx, obsdomain.AccountSnapshot{
			AccountID: account.AccountID, Provider: string(account.Provider), CredentialRefID: account.CredentialRefID,
		})
		if resolveErr != nil || !ok {
			continue
		}
		for _, dataSource := range []string{"logs", "traces"} {
			observations, scanErr := s.client.ListServiceWorkloadObservations(ctx, endpoint, dataSource, from, to)
			if scanErr != nil {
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
	return out, nil
}
