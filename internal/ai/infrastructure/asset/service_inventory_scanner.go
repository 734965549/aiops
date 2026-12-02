package asset

import (
	"context"
	"strings"
	"time"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	"github.com/734965549/aiops/internal/observability/infrastructure/provider/signoz"
	"github.com/734965549/aiops/pkg/logger"
)

// ServiceInventorySigNozScanner 扫描启用 SigNoz 账号近 24h 真实有数据的服务名清单。
// 日志与链路两个数据源都尝试，任一失败不阻断另一源；无凭证账号静默跳过（与观测采集降级语义一致）。
type ServiceInventorySigNozScanner struct {
	accounts integdomain.AccountRepository
	resolver *signoz.EndpointResolver
	client   *signoz.Client
	window   time.Duration
}

func NewServiceInventorySigNozScanner(accounts integdomain.AccountRepository, resolver *signoz.EndpointResolver) *ServiceInventorySigNozScanner {
	return &ServiceInventorySigNozScanner{accounts: accounts, resolver: resolver, client: signoz.NewClient(), window: 24 * time.Hour}
}

func (s *ServiceInventorySigNozScanner) ScanServiceNames(ctx context.Context) ([]assetapp.ServiceInventoryItem, error) {
	if s == nil || s.accounts == nil || s.resolver == nil || s.client == nil {
		return nil, nil
	}
	enabled := true
	accounts, err := s.accounts.List(ctx, integdomain.AccountFilter{Provider: string(integdomain.ProviderSigNoz), Enabled: &enabled, Limit: 20})
	if err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		return nil, nil
	}
	now := time.Now().UTC()
	from := now.Add(-s.window).UnixMilli()
	to := now.UnixMilli()
	merged := map[string]*assetapp.ServiceInventoryItem{}
	for _, account := range accounts {
		endpoint, ok, err := s.resolver.Resolve(ctx, obsdomain.AccountSnapshot{
			AccountID: account.AccountID, Provider: string(account.Provider), CredentialRefID: account.CredentialRefID,
		})
		if err != nil || !ok {
			continue
		}
		for _, dataSource := range []string{"logs", "traces"} {
			counts, err := s.client.ListServiceCounts(ctx, endpoint, dataSource, from, to)
			if err != nil {
				logger.From(ctx).Warn("signoz service inventory scan failed",
					logger.String("account_id", account.AccountID), logger.String("data_source", dataSource), logger.Error(err))
				continue
			}
			for _, count := range counts {
				name := strings.TrimSpace(count.Name)
				if name == "" {
					continue
				}
				key := account.AccountID + "/" + name
				item, exists := merged[key]
				if !exists {
					item = &assetapp.ServiceInventoryItem{Name: name, AccountID: account.AccountID}
					merged[key] = item
				}
				item.EntryCount += count.Count
			}
		}
	}
	out := make([]assetapp.ServiceInventoryItem, 0, len(merged))
	for _, item := range merged {
		out = append(out, *item)
	}
	return out, nil
}

var _ assetapp.ServiceInventoryScanner = (*ServiceInventorySigNozScanner)(nil)
