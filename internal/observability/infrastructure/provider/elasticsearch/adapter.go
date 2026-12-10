package elasticsearch

import (
	"context"

	integdomain "github.com/734965549/aiops/internal/integration/domain"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/internal/observability/domain"
	"github.com/734965549/aiops/internal/observability/infrastructure/provider/fake"
)

// Adapter Elasticsearch/OpenSearch 只读日志观测 Adapter（批次 7d）。
// 账号凭证材料含 base_url 时走真实 HTTP API（POST /<index>/_search，query DSL）；
// 未配置凭证的账号回退 fake scaffold（数据自带 fake=true 标签），与 loki/signoz 同语义。
// ES 仅实现 LogSearchPort——不承担指标/链路/拓扑能力（契约 §4.1 能力矩阵登记）。
type Adapter struct {
	inner    *fake.Provider
	client   *Client
	resolver *EndpointResolver
}

func NewAdapter(resolver *EndpointResolver) *Adapter {
	return &Adapter{inner: fake.New(string(integdomain.ProviderElasticsearch)), client: NewClient(), resolver: resolver}
}

func (a *Adapter) ProviderType() string { return string(integdomain.ProviderElasticsearch) }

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

func (a *Adapter) SearchLogs(ctx context.Context, pctx domain.ProviderContext, q domain.LogQuery) ([]domain.LogEntry, error) {
	ep, err := a.realEndpoint(ctx, pctx)
	if err != nil {
		return nil, err
	}
	if ep == nil {
		return a.inner.SearchLogs(ctx, pctx, q)
	}
	return a.client.SearchLogs(ctx, *ep, q)
}

var (
	_ obsapp.ProviderEntry = (*Adapter)(nil)
	_ obsapp.LogSearchPort = (*Adapter)(nil)
)
