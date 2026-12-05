package huawei

// listELB/listCCE 从 resource_client.go 抽取（批次 3.6b/3.6c 规模控制）：
// 两类型为 hybrid 增强与关系发现的重点类型，member/node 采集逻辑内聚于此。

import (
	"context"
	"strings"

	ccemodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/cce/v3/model"
	elbmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/elb/v3/model"

	"github.com/734965549/aiops/internal/observability/domain"
)

func (c *ResourceClient) listELB(ctx context.Context, cred AKSKCredential, projectID, region string, limit int) ([]domain.CloudResource, error) {
	client, err := newELBClient(cred, projectID, region)
	if err != nil {
		return nil, err
	}
	pageLimit := int32(min(limit, 2000))
	out := make([]domain.CloudResource, 0, limit)
	// member 采集 API 调用预算：单次 listELB 上限 100 次 ListMembers 调用，
	// 防止大规模 ELB 部署下同步时长不可控；耗尽后剩余 LB 标记 member_fetch_incomplete。
	memberBudget := 100
	var marker *string
	for len(out) < limit {
		req := &elbmodel.ListLoadBalancersRequest{
			Limit:  &pageLimit,
			Marker: marker,
		}
		resp, err := client.ListLoadBalancers(req)
		if err != nil {
			logResourceError(ctx, "elb", region, err)
			return nil, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Loadbalancers == nil || len(*resp.Loadbalancers) == 0 {
			break
		}
		for _, lb := range *resp.Loadbalancers {
			mapped := mapELBLoadBalancer(region, lb)
			attachELBMemberLabels(ctx, client, lb, &mapped, &memberBudget)
			out = append(out, mapped)
			if len(out) >= limit {
				break
			}
		}
		if resp.PageInfo == nil || resp.PageInfo.NextMarker == nil || strings.TrimSpace(*resp.PageInfo.NextMarker) == "" {
			break
		}
		next := strings.TrimSpace(*resp.PageInfo.NextMarker)
		marker = &next
	}
	return out, nil
}

func (c *ResourceClient) listCCE(ctx context.Context, cred AKSKCredential, projectID, region string, limit int) ([]domain.CloudResource, error) {
	client, err := newCCEClient(cred, projectID, region)
	if err != nil {
		return nil, err
	}
	resp, err := client.ListClusters(&ccemodel.ListClustersRequest{})
	if err != nil {
		logResourceError(ctx, "cce", region, err)
		return nil, mapHuaweiAPIError(err)
	}
	out := make([]domain.CloudResource, 0, limit)
	if resp == nil || resp.Items == nil {
		return out, nil
	}
	// node 采集预算：每集群一次 ListNodes 调用，上限 50 集群。
	nodeBudget := cceNodeAPICallBudget
	for _, cluster := range *resp.Items {
		mapped := mapCCECluster(region, cluster)
		attachCCENodeLabels(ctx, client, cluster, &mapped, &nodeBudget)
		out = append(out, mapped)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// listEVS 列举云硬盘，offset 分页。见 ops/huawei-ces-sync-contract.md §8.2 EVS 增强。
