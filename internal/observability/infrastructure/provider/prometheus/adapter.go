package prometheus

import (
	"context"

	integdomain "github.com/734965549/aiops/internal/integration/domain"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/internal/observability/domain"
	"github.com/734965549/aiops/internal/observability/infrastructure/provider/fake"
)

// Adapter Prometheus 只读观测 Adapter。
// 账号凭证材料含 base_url 时走真实 HTTP API（/api/v1/query_range、/api/v1/rules）；
// 未配置凭证的账号回退 fake scaffold（数据自带 fake=true 标签），与 signoz 同语义。
type Adapter struct {
	inner    *fake.Provider
	client   *Client
	resolver *EndpointResolver
}

func NewAdapter(resolver *EndpointResolver) *Adapter {
	return &Adapter{inner: fake.New(string(integdomain.ProviderPrometheus)), client: NewClient(), resolver: resolver}
}

func (a *Adapter) ProviderType() string { return string(integdomain.ProviderPrometheus) }

// realEndpoint 解析真实端点；未配置返回 nil,nil，配置错误显式失败不回退。
func (a *Adapter) realEndpoint(ctx context.Context, pctx domain.ProviderContext) (*Endpoint, error) {
	if a.resolver == nil || a.client == nil {
		return nil, nil
	}
	ep, ok, err := a.resolver.Resolve(ctx, pctx.Account)
	if err != nil || !ok {
		return nil, err
	}
	return &ep, nil
}

func (a *Adapter) QueryMetrics(ctx context.Context, pctx domain.ProviderContext, q domain.MetricQuery) ([]domain.MetricSeries, error) {
	ep, err := a.realEndpoint(ctx, pctx)
	if err != nil {
		return nil, err
	}
	if ep == nil {
		return a.inner.QueryMetrics(ctx, pctx, q)
	}
	expr, err := buildRangeQuery(q)
	if err != nil {
		return nil, err
	}
	return a.client.QueryRange(ctx, *ep, expr, q.From, q.To, q.Period)
}

func (a *Adapter) ListAlertRules(ctx context.Context, pctx domain.ProviderContext, q domain.AlertRuleQuery) ([]domain.AlertRule, error) {
	ep, err := a.realEndpoint(ctx, pctx)
	if err != nil {
		return nil, err
	}
	if ep == nil {
		return a.inner.ListAlertRules(ctx, pctx, q)
	}
	return a.client.ListAlertRules(ctx, *ep, q)
}

var (
	_ obsapp.ProviderEntry      = (*Adapter)(nil)
	_ obsapp.MetricQueryPort    = (*Adapter)(nil)
	_ obsapp.AlertRuleQueryPort = (*Adapter)(nil)
)
