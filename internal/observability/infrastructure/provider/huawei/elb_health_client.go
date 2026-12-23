package huawei

import (
	"context"
	"strings"

	elbmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/elb/v3/model"
)

// ELB 后端主机组健康明细只读客户端（排除无可用资源归属判断的后端范围缺口）。
// 复用华为 ELB v3 OpenAPI：ListListeners / ListPools / ListMembers，全部只读。
// 云端 member.operating_status 与 reason.reason_code 是定位“哪台后端异常、为何异常”
// 的一手证据；ECS 存在性/名称/用途由调用方结合 CMDB 资源补齐。
const elbHealthListLimit = 200

type ELBBackendHealthListener struct {
	ID            string
	Name          string
	Protocol      string
	ProtocolPort  int32
	DefaultPoolID string
	Description   string
}

type ELBBackendHealthMember struct {
	ID                      string
	Name                    string
	Address                 string
	ProtocolPort            int32
	InstanceID              string
	MemberType              string
	OperatingStatus         string
	ReasonCode              string
	ExpectedResponse        string
	HealthcheckResponse     string
	ListenerID              string
	ListenerOperatingStatus string
	UpdatedAt               string
}

type ELBBackendHealthPool struct {
	ID              string
	Name            string
	Protocol        string
	LBAlgorithm     string
	Description     string
	HealthMonitorID string
	ListenerIDs     []string
	Members         []ELBBackendHealthMember
}

type ELBBackendHealthSnapshot struct {
	Listeners []ELBBackendHealthListener
	Pools     []ELBBackendHealthPool
}

type ELBBackendHealthClient interface {
	FetchLoadBalancerBackends(ctx context.Context, cred AKSKCredential, projectID, region, loadBalancerID string) (*ELBBackendHealthSnapshot, error)
}

type elbBackendHealthClient struct{}

func NewELBBackendHealthClient() ELBBackendHealthClient { return &elbBackendHealthClient{} }

func (c *elbBackendHealthClient) FetchLoadBalancerBackends(ctx context.Context, cred AKSKCredential, projectID, region, loadBalancerID string) (*ELBBackendHealthSnapshot, error) {
	client, err := newELBClient(cred, projectID, region)
	if err != nil {
		return nil, err
	}
	lbID := strings.TrimSpace(loadBalancerID)
	if lbID == "" {
		return &ELBBackendHealthSnapshot{}, nil
	}
	limit := int32(elbHealthListLimit)
	listenersResp, err := callNativeListWithRetry(ctx, region, "elb list listeners", func() (*elbmodel.ListListenersResponse, error) {
		return client.ListListeners(&elbmodel.ListListenersRequest{LoadbalancerId: &[]string{lbID}, Limit: &limit})
	})
	if err != nil {
		return nil, err
	}
	poolsResp, err := callNativeListWithRetry(ctx, region, "elb list pools", func() (*elbmodel.ListPoolsResponse, error) {
		return client.ListPools(&elbmodel.ListPoolsRequest{LoadbalancerId: &[]string{lbID}, Limit: &limit})
	})
	if err != nil {
		return nil, err
	}
	out := &ELBBackendHealthSnapshot{}
	if listenersResp != nil && listenersResp.Listeners != nil {
		for _, l := range *listenersResp.Listeners {
			out.Listeners = append(out.Listeners, ELBBackendHealthListener{
				ID: strings.TrimSpace(l.Id), Name: strings.TrimSpace(l.Name),
				Protocol: strings.TrimSpace(l.Protocol), ProtocolPort: l.ProtocolPort,
				DefaultPoolID: strings.TrimSpace(l.DefaultPoolId), Description: strings.TrimSpace(l.Description),
			})
		}
	}
	if poolsResp == nil || poolsResp.Pools == nil {
		return out, nil
	}
	for _, p := range *poolsResp.Pools {
		pool := ELBBackendHealthPool{
			ID: strings.TrimSpace(p.Id), Name: strings.TrimSpace(p.Name),
			Protocol: strings.TrimSpace(p.Protocol), LBAlgorithm: strings.TrimSpace(p.LbAlgorithm),
			Description: strings.TrimSpace(p.Description), HealthMonitorID: strings.TrimSpace(p.HealthmonitorId),
		}
		for _, ref := range p.Listeners {
			if id := strings.TrimSpace(ref.Id); id != "" {
				pool.ListenerIDs = append(pool.ListenerIDs, id)
			}
		}
		memberLimit := int32(100)
		membersResp, err := callNativeListWithRetry(ctx, region, "elb list members", func() (*elbmodel.ListMembersResponse, error) {
			return client.ListMembers(&elbmodel.ListMembersRequest{PoolId: pool.ID, Limit: &memberLimit})
		})
		if err != nil {
			// 单池成员读取失败：返回错误由调用方决定是否整体降级（当前按 error 如实呈现）。
			return nil, err
		}
		if membersResp != nil && membersResp.Members != nil {
			for _, m := range *membersResp.Members {
				pool.Members = append(pool.Members, mapELBMember(m))
			}
		}
		out.Pools = append(out.Pools, pool)
	}
	return out, nil
}

func mapELBMember(m elbmodel.Member) ELBBackendHealthMember {
	member := ELBBackendHealthMember{
		ID: strings.TrimSpace(m.Id), Name: strings.TrimSpace(m.Name),
		Address: strings.TrimSpace(m.Address), ProtocolPort: m.ProtocolPort,
		MemberType: strings.TrimSpace(valueOrEmpty(m.MemberType)), OperatingStatus: strings.TrimSpace(m.OperatingStatus),
	}
	if m.InstanceId != nil {
		member.InstanceID = strings.TrimSpace(*m.InstanceId)
	}
	if len(m.Status) > 0 {
		status := m.Status[0]
		member.ListenerID = strings.TrimSpace(status.ListenerId)
		member.ListenerOperatingStatus = strings.TrimSpace(status.OperatingStatus)
		member.UpdatedAt = strings.TrimSpace(valueOrEmpty(status.UpdatedAt))
		if status.Reason != nil {
			member.ReasonCode = strings.TrimSpace(status.Reason.ReasonCode)
			member.ExpectedResponse = strings.TrimSpace(status.Reason.ExpectedResponse)
			member.HealthcheckResponse = strings.TrimSpace(status.Reason.HealthcheckResponse)
		}
	}
	if m.Reason != nil {
		if member.ReasonCode == "" {
			member.ReasonCode = strings.TrimSpace(m.Reason.ReasonCode)
		}
		if member.ExpectedResponse == "" {
			member.ExpectedResponse = strings.TrimSpace(m.Reason.ExpectedResponse)
		}
		if member.HealthcheckResponse == "" {
			member.HealthcheckResponse = strings.TrimSpace(m.Reason.HealthcheckResponse)
		}
	}
	if m.UpdatedAt != nil && member.UpdatedAt == "" {
		member.UpdatedAt = strings.TrimSpace(*m.UpdatedAt)
	}
	return member
}

func valueOrEmpty(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
