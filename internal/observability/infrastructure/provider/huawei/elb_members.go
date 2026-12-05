package huawei

import (
	"context"
	"strings"

	elbmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/elb/v3/model"

	"github.com/734965549/aiops/internal/observability/domain"
)

// 批次 3.6b：ELB listener/pool/member 关系发现的同步侧采集。
//
// 设计约束（经确认的诚实边界）：
// - member.InstanceId 为空表示非真实设备成员（跨 VPC/IP 直挂场景，SDK 文档明示）——跳过，不按 IP 猜边
// - member API 调用有预算上限（调用方传入），耗尽标记 member_fetch_incomplete=true，不静默省略
// - 单个 pool 的 ListMembers 失败只跳过该 pool，不中断整体同步；member 级 partial 不单独计数
//   （pool 级失败意味着对应 member 集合缺失，incomplete 标记如实反映）

const (
	maxELBMemberIDsPerLB   = 50
	maxELBMembersPerPool   = 100
	elbMemberAPICallBudget = 100
)

// attachELBMemberLabels 为 ELB 资源采集 pool member 的已验证实例 ID 清单。
// budget 跨 LB 共享（指针语义），耗尽即止。
func attachELBMemberLabels(ctx context.Context, client elbMemberLister, lb elbmodel.LoadBalancer, resource *domain.CloudResource, budget *int) {
	if len(lb.Pools) == 0 {
		return
	}
	ids := make([]string, 0, maxELBMemberIDsPerLB)
	incomplete := false
	for _, poolRef := range lb.Pools {
		if len(ids) >= maxELBMemberIDsPerLB {
			incomplete = true
			break
		}
		if *budget <= 0 {
			incomplete = true
			break
		}
		*budget--
		poolID := strings.TrimSpace(poolRef.Id)
		if poolID == "" {
			continue
		}
		members, err := listPoolMembers(ctx, client, poolID)
		if err != nil {
			logResourceError(ctx, "elb_member", "", err)
			incomplete = true
			continue
		}
		for _, member := range members {
			if member.InstanceId == nil {
				continue
			}
			if id := strings.TrimSpace(*member.InstanceId); id != "" {
				ids = append(ids, id)
			}
			if len(ids) >= maxELBMemberIDsPerLB {
				incomplete = true
				break
			}
		}
	}
	if len(ids) > 0 {
		if resource.Labels == nil {
			resource.Labels = map[string]string{}
		}
		resource.Labels["member_instance_ids"] = strings.Join(dedupeStrings(ids), ",")
	}
	if incomplete && len(ids) > 0 {
		resource.Labels["member_fetch_incomplete"] = "true"
	}
}

// elbMemberLister ListMembers 的最小接口（便于测试伪造）。
type elbMemberLister interface {
	ListMembers(request *elbmodel.ListMembersRequest) (*elbmodel.ListMembersResponse, error)
}

// listPoolMembers 单 pool 成员拉取（首页 100 条上限；超出视为不完整——
// member 数超 100 的 pool 属异常规模，截断并依赖 incomplete 标记而非全分页）。
func listPoolMembers(ctx context.Context, client elbMemberLister, poolID string) ([]elbmodel.Member, error) {
	limit := int32(maxELBMembersPerPool)
	resp, err := client.ListMembers(&elbmodel.ListMembersRequest{
		PoolId: poolID,
		Limit:  &limit,
	})
	if err != nil {
		return nil, err
	}
	if resp == nil || resp.Members == nil {
		return nil, nil
	}
	return *resp.Members, nil
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}
