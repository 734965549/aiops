package asset

import (
	"context"
	"strings"
	"sync"
	"time"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	integdomain "github.com/734965549/aiops/internal/integration/domain"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	"github.com/734965549/aiops/internal/observability/infrastructure/provider/signoz"
	"github.com/734965549/aiops/pkg/logger"
)

// ServiceInventorySigNozScanner 扫描启用 SigNoz 账号近期真实有数据的服务名清单。
// 日志与链路两个数据源都尝试，任一失败不阻断另一源；无凭证账号静默跳过（与观测采集降级语义一致）。
//
// 扫描窗口自适应（批次 L11）：窗口有效性随部署规模差异巨大——203 实测 24h/1h/30m 的
// groupBy 聚合均被 SigNoz 服务端以 500（ClickHouse resource bytes limit）拒绝，
// 仅短窗口可查。扫描从 24h 起步，遇服务端 5xx 逐次减半（下限 10m），
// 并把每个账号+数据源的可用窗口缓存在内存中，后续扫描直接从上次可用窗口开始。
// 收窄的窗口意味着覆盖是 best-effort（静默期超窗的服务本轮不可见），
// 降级过程写 warn 日志如实呈现；这不改变候选的证据语义——候选仍以真实遥测存在为前提。
type ServiceInventorySigNozScanner struct {
	accounts integdomain.AccountRepository
	resolver *signoz.EndpointResolver
	client   *signoz.Client
	window   time.Duration

	mu           sync.Mutex
	validWindows map[string]time.Duration
}

const (
	// scanFloorWindow 是窗口减半的下限：低于此窗口扫描失去盘点意义，直接放弃该源。
	scanFloorWindow = 10 * time.Minute
)

func NewServiceInventorySigNozScanner(accounts integdomain.AccountRepository, resolver *signoz.EndpointResolver) *ServiceInventorySigNozScanner {
	return &ServiceInventorySigNozScanner{
		accounts: accounts, resolver: resolver, client: signoz.NewClient(),
		window: 24 * time.Hour, validWindows: map[string]time.Duration{},
	}
}

// windowFor 返回该账号+数据源上次扫描成功的窗口；无记录时用初始窗口。
func (s *ServiceInventorySigNozScanner) windowFor(key string) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w, ok := s.validWindows[key]; ok {
		return w
	}
	return s.window
}

func (s *ServiceInventorySigNozScanner) rememberWindow(key string, window time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.validWindows[key] = window
}

// listWithAdaptiveWindow 以自适应窗口调用 ListServiceCounts：从缓存/初始窗口起步，
// 服务端 5xx（资源限制）逐次减半重试，成功即记忆窗口；4xx/网络等错误不重试。
// 返回值 degraded 报告实际窗口是否小于初始窗口（供调用方记日志）。
func (s *ServiceInventorySigNozScanner) listWithAdaptiveWindow(ctx context.Context, endpoint signoz.Endpoint, dataSource, cacheKey string, now time.Time) ([]signoz.ServiceCount, time.Duration, error) {
	window := s.windowFor(cacheKey)
	for {
		from := now.Add(-window).UnixMilli()
		to := now.UnixMilli()
		counts, err := s.client.ListServiceCounts(ctx, endpoint, dataSource, from, to)
		if err == nil {
			s.rememberWindow(cacheKey, window)
			return counts, window, nil
		}
		if !signoz.IsServerSideQueryRangeError(err) || window <= scanFloorWindow {
			return nil, window, err
		}
		window /= 2
		if window < scanFloorWindow {
			window = scanFloorWindow
		}
	}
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
	merged := map[string]*assetapp.ServiceInventoryItem{}
	for _, account := range accounts {
		endpoint, ok, err := s.resolver.Resolve(ctx, obsdomain.AccountSnapshot{
			AccountID: account.AccountID, Provider: string(account.Provider), CredentialRefID: account.CredentialRefID,
		})
		if err != nil || !ok {
			continue
		}
		for _, dataSource := range []string{"logs", "traces"} {
			cacheKey := account.AccountID + "/" + dataSource
			counts, usedWindow, err := s.listWithAdaptiveWindow(ctx, endpoint, dataSource, cacheKey, now)
			if err != nil {
				logger.From(ctx).Warn("signoz service inventory scan failed",
					logger.String("account_id", account.AccountID), logger.String("data_source", dataSource), logger.Error(err))
				continue
			}
			if usedWindow < s.window {
				logger.From(ctx).Warn("signoz service inventory scan window degraded",
					logger.String("account_id", account.AccountID), logger.String("data_source", dataSource),
					logger.String("effective_window", usedWindow.String()))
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
