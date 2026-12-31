package signoz

import (
	"context"

	integdomain "github.com/734965549/aiops/internal/integration/domain"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/internal/observability/domain"
	"github.com/734965549/aiops/internal/observability/infrastructure/provider/fake"
)

// Adapter SigNoz 只读观测 Adapter。
// 账号凭证材料含 base_url 时走真实 query_range v3 查询；未配置凭证的账号回退
// fake scaffold（数据自带 fake=true 标签），与第一阶段占位语义保持一致。
// metrics/topology 于 2026-12-04 接入真实查询（topology 为 trace 派生，均未经实例实测，契约如实登记）；alert rules 尚无真实实现，继续走 fake 并在契约中如实登记。
type Adapter struct {
	inner    *fake.Provider
	client   *Client
	resolver *EndpointResolver
}

func NewAdapter(resolver *EndpointResolver) *Adapter {
	return &Adapter{inner: fake.New(string(integdomain.ProviderSigNoz)), client: NewClient(), resolver: resolver}
}

func (a *Adapter) ProviderType() string { return string(integdomain.ProviderSigNoz) }

func (a *Adapter) QueryMetrics(ctx context.Context, pctx domain.ProviderContext, q domain.MetricQuery) ([]domain.MetricSeries, error) {
	ep, err := a.realEndpoint(ctx, pctx)
	if err != nil {
		return nil, err
	}
	if ep != nil {
		return a.client.QueryMetrics(ctx, *ep, q)
	}
	return a.inner.QueryMetrics(ctx, pctx, q)
}

// realEndpoint 解析真实端点；未配置返回 nil,false,nil，配置错误显式失败不回退。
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

func (a *Adapter) SearchLogs(ctx context.Context, pctx domain.ProviderContext, q domain.LogQuery) ([]domain.LogEntry, error) {
	ep, err := a.realEndpoint(ctx, pctx)
	if err != nil {
		return nil, err
	}
	if ep != nil {
		return a.client.SearchLogs(ctx, *ep, q)
	}
	return a.inner.SearchLogs(ctx, pctx, q)
}

func (a *Adapter) QueryTraces(ctx context.Context, pctx domain.ProviderContext, q domain.TraceQuery) ([]domain.TraceSpan, error) {
	ep, err := a.realEndpoint(ctx, pctx)
	if err != nil {
		return nil, err
	}
	if ep != nil {
		return a.client.QueryTraces(ctx, *ep, q)
	}
	return a.inner.QueryTraces(ctx, pctx, q)
}

// QueryDBTraces 实现 obsapp.DBTraceQueryPort：服务端 db.system exists 过滤 + k8s 资源属性。
func (a *Adapter) QueryDBTraces(ctx context.Context, pctx domain.ProviderContext, q domain.TraceQuery) ([]domain.TraceSpan, error) {
	ep, err := a.realEndpoint(ctx, pctx)
	if err != nil {
		return nil, err
	}
	if ep != nil {
		return a.client.QueryDBTraces(ctx, *ep, q)
	}
	return a.inner.QueryTraces(ctx, pctx, q)
}

func (a *Adapter) QueryTopology(ctx context.Context, pctx domain.ProviderContext, q domain.TopologyQuery) (*domain.TopologySnapshot, error) {
	ep, err := a.realEndpoint(ctx, pctx)
	if err != nil {
		return nil, err
	}
	if ep != nil {
		return a.client.QueryTopology(ctx, *ep, q)
	}
	return a.inner.QueryTopology(ctx, pctx, q)
}

func (a *Adapter) ListAlertRules(ctx context.Context, pctx domain.ProviderContext, q domain.AlertRuleQuery) ([]domain.AlertRule, error) {
	return a.inner.ListAlertRules(ctx, pctx, q)
}

var (
	_ obsapp.ProviderEntry      = (*Adapter)(nil)
	_ obsapp.MetricQueryPort    = (*Adapter)(nil)
	_ obsapp.LogSearchPort      = (*Adapter)(nil)
	_ obsapp.TraceQueryPort     = (*Adapter)(nil)
	_ obsapp.TopologyQueryPort  = (*Adapter)(nil)
	_ obsapp.AlertRuleQueryPort = (*Adapter)(nil)
	_ obsapp.DBTraceQueryPort   = (*Adapter)(nil)
)
