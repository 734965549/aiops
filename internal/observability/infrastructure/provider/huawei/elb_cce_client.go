package huawei

// listELB/listCCE 与对应 SDK client 构造。
// 两类型为 hybrid 增强与关系发现的重点类型，member/node 采集逻辑内聚于此。
//
// 分页审计结论（native-first N1）：
//   - ELB：marker 分页，游标取自响应 PageInfo.NextMarker（官方游标，最可靠）；
//   - CCE：ListClusters 无分页参数，API 语义为单调用返回项目下全部集群，
//     响应无截断字段——完整性由 API 语义保证（complete by construction）；
//     超出 budget 的裁剪仍按 Truncated 判定（此时持久化集合不完整）。
//
// member/node 采集是两阶段结构：先分页收集原始清单并按 budget 裁剪，
// 再仅为保留的资源调用 ListMembers/ListNodes——避免被裁剪探测项白耗 member/node 调用预算。

import (
	"context"
	"strings"

	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	cce "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/cce/v3"
	ccemodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/cce/v3/model"
	elb "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/elb/v3"
	elbmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/elb/v3/model"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

func (c *ResourceClient) listELB(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newELBClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 2000))
	raw := make([]elbmodel.LoadBalancer, 0, budget+1)
	var marker *string
	for len(raw) <= budget {
		req := &elbmodel.ListLoadBalancersRequest{
			Limit:  &pageLimit,
			Marker: marker,
			// N4b：ELB v3 EP 过滤为数组形态。
			EnterpriseProjectId: epFilterListPtr(epID),
		}
		resp, err := callNativeListWithRetry(ctx, region, "elb list loadbalancers page", func() (*elbmodel.ListLoadBalancersResponse, error) {
			return client.ListLoadBalancers(req)
		})
		if err != nil {
			logResourceError(ctx, "elb", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Loadbalancers == nil || len(*resp.Loadbalancers) == 0 {
			break
		}
		for _, lb := range *resp.Loadbalancers {
			raw = append(raw, lb)
			if len(raw) > budget {
				break
			}
		}
		if len(raw) > budget {
			break
		}
		if resp.PageInfo == nil || resp.PageInfo.NextMarker == nil || strings.TrimSpace(*resp.PageInfo.NextMarker) == "" {
			break
		}
		next := strings.TrimSpace(*resp.PageInfo.NextMarker)
		marker = &next
	}
	truncated := len(raw) > budget
	if truncated {
		raw = raw[:budget]
	}
	// 第二阶段：仅为保留的 LB 采集 member 标签。member 采集 API 调用预算：
	// 单次 listELB 上限 100 次 ListMembers 调用，防止大规模 ELB 部署下同步时长不可控；
	// 耗尽后剩余 LB 标记 member_fetch_incomplete。
	memberBudget := elbMemberAPICallBudget
	out := make([]domain.CloudResource, 0, len(raw))
	for _, lb := range raw {
		mapped := mapELBLoadBalancer(region, lb)
		attachELBMemberLabels(ctx, client, lb, &mapped, &memberBudget)
		out = append(out, mapped)
	}
	return NativeTypeResult{Resources: out, Truncated: truncated}, nil
}

func (c *ResourceClient) listCCE(ctx context.Context, cred AKSKCredential, projectID, region string, budget int) (NativeTypeResult, error) {
	client, err := newCCEClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	resp, err := callNativeListWithRetry(ctx, region, "cce list clusters", func() (*ccemodel.ListClustersResponse, error) {
		return client.ListClusters(&ccemodel.ListClustersRequest{})
	})
	if err != nil {
		logResourceError(ctx, "cce", region, err)
		return NativeTypeResult{}, mapHuaweiAPIError(err)
	}
	if resp == nil || resp.Items == nil {
		return NativeTypeResult{Resources: []domain.CloudResource{}}, nil
	}
	clusters := *resp.Items
	truncated := len(clusters) > budget
	if truncated {
		clusters = clusters[:budget]
	}
	// 第二阶段：node 采集预算——每集群一次 ListNodes 调用，上限 50 集群。
	nodeBudget := cceNodeAPICallBudget
	out := make([]domain.CloudResource, 0, len(clusters))
	for _, cluster := range clusters {
		mapped := mapCCECluster(region, cluster)
		attachCCENodeLabels(ctx, client, cluster, &mapped, &nodeBudget)
		out = append(out, mapped)
	}
	return NativeTypeResult{Resources: out, Truncated: truncated}, nil
}

func newELBClient(cred AKSKCredential, projectID, region string) (*elb.ElbClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("elb", region)
	if err != nil {
		return nil, err
	}
	client := elb.NewElbClient(
		elb.ElbClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei elb client failed")
	}
	return client, nil
}

func newCCEClient(cred AKSKCredential, projectID, region string) (*cce.CceClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("cce", region)
	if err != nil {
		return nil, err
	}
	client := cce.NewCceClient(
		cce.CceClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei cce client failed")
	}
	return client, nil
}
