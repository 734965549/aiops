package asset

import (
	"context"
	"strings"

	assetdomain "github.com/734965549/aiops/internal/asset/domain"
	aiapplication "github.com/734965549/aiops/internal/ai/application"
)

// resourceIPLister 是匹配器依赖的最小 asset 仓储面。
type resourceIPLister interface {
	ListByPrivateIP(ctx context.Context, integrationAccountID, region, privateIP string) ([]assetdomain.Resource, error)
}

// SessionIPMatcherAdapter 把 CMDB 私网 IP 精确查询适配为 AI 采集端口。
type SessionIPMatcherAdapter struct {
	resources resourceIPLister
}

func NewSessionIPMatcherAdapter(resources resourceIPLister) *SessionIPMatcherAdapter {
	return &SessionIPMatcherAdapter{resources: resources}
}

var _ aiapplication.SessionResourceIPMatcher = (*SessionIPMatcherAdapter)(nil)

func (a *SessionIPMatcherAdapter) MatchResourceByPrivateIP(ctx context.Context, userID string, q aiapplication.SessionResourceIPMatchQuery) (*aiapplication.SessionResourceIPMatch, error) {
	if a == nil || a.resources == nil {
		return nil, nil
	}
	ip := strings.TrimSpace(q.PrivateIP)
	if ip == "" {
		return nil, nil
	}
	rows, err := a.resources.ListByPrivateIP(ctx, q.AccountID, q.Region, ip)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	if len(rows) > 1 {
		// 共享 IP / 代理层 / SNAT 场景：多命中意味着不能确定归属，放弃而不是猜测。
		return &aiapplication.SessionResourceIPMatch{Ambiguous: true}, nil
	}
	_ = userID // 数据范围校验由仓储查询的账号边界承担；用户级 scope 在采集链路入口处已校验。
	return &aiapplication.SessionResourceIPMatch{
		ResourceID: rows[0].ID, ResourceName: rows[0].Name,
		CloudResourceID: rows[0].CloudResourceID, CloudResourceType: rows[0].CloudResourceType,
	}, nil
}
