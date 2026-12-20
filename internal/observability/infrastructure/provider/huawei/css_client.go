package huawei

// CSS 云搜索集群原生只读采集。ProviderRef=集群 id。
// 该 API 无 EP 请求参数；EP 过滤使用响应 enterpriseProjectId 在客户端完成。

import (
	"context"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	css "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/css/v1"
	cssmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/css/v1/model"
)

func newCSSClient(cred AKSKCredential, projectID, region string) (*css.CssClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("css", region)
	if err != nil {
		return nil, err
	}
	client := css.NewCssClient(
		css.CssClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei css client failed")
	}
	return client, nil
}

// listCSS 列举 CSS 集群。分页审计：CSS 的 offset 是从 1 开始的位置值
// （不是多数 API 的 0 起始跳过数；offset=0 会被服务端拒绝），首页必须省略 Offset。
// 文档将 offset 取值上限登记为 1000，因此满页覆盖到第 1000 个位置后无法继续权威探测，
// 保守标记 Truncated。截断探测内置，见 §13.1。
func (c *ResourceClient) listCSS(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newCSSClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 100))
	start := int32(1)
	forceTruncated := false
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &cssmodel.ListClustersDetailsRequest{Limit: &pageLimit}
		if start > 1 {
			req.Offset = &start
		}
		resp, err := callNativeListWithRetry(ctx, region, "css list clusters page", func() (*cssmodel.ListClustersDetailsResponse, error) {
			return client.ListClustersDetails(req)
		})
		if err != nil {
			logResourceError(ctx, "css", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Clusters == nil || len(*resp.Clusters) == 0 {
			break
		}
		clusters := *resp.Clusters
		for _, cluster := range clusters {
			if !epClientSideMatch(trimStringPtr(cluster.EnterpriseProjectId), epID) {
				continue
			}
			out = append(out, mapCSSCluster(region, cluster))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(clusters)) < pageLimit {
			break
		}
		lastPosition := start + int32(len(clusters)) - 1
		if lastPosition >= 1000 {
			forceTruncated = true
			break
		}
		start += int32(len(clusters))
	}
	result := trimNativeTypeResult(out, budget)
	if forceTruncated {
		result.Truncated = true
	}
	return result, nil
}

func mapCSSCluster(region string, cluster cssmodel.ClusterList) domain.CloudResource {
	id := trimStringPtr(cluster.Id)
	name := firstNonEmpty(trimStringPtr(cluster.Name), id)
	labels := map[string]string{}
	if v := trimStringPtr(cluster.VpcId); v != "" {
		labels["vpc_id"] = v
	}
	if v := trimStringPtr(cluster.SubnetId); v != "" {
		labels["subnet_id"] = v
	}
	if v := trimStringPtr(cluster.SecurityGroupId); v != "" {
		labels["security_group_id"] = v
	}
	if v := trimStringPtr(cluster.Endpoint); v != "" {
		labels["endpoint"] = v
	}
	if v := trimStringPtr(cluster.PublicIp); v != "" {
		labels["public_ip"] = v
	}
	if cluster.Datastore != nil {
		if v := trimStringPtr(cluster.Datastore.Type); v != "" {
			labels["datastore_type"] = v
		}
		if v := trimStringPtr(cluster.Datastore.Version); v != "" {
			labels["datastore_version"] = v
		}
	}
	if cluster.Instances != nil {
		labels["node_count"] = int32Label(int32(len(*cluster.Instances)))
	}
	if v := trimStringPtr(cluster.EnterpriseProjectId); v != "" {
		labels["enterprise_project_id"] = v
	}
	if v := trimStringPtr(cluster.Created); v != "" {
		labels["created_at"] = v
	}
	if v := trimStringPtr(cluster.Updated); v != "" {
		labels["updated_at"] = v
	}
	return domain.CloudResource{
		ResourceID:  "css-" + id,
		Name:        name,
		Type:        "css",
		Region:      region,
		Status:      trimStringPtr(cluster.Status),
		ProviderRef: id,
		Labels:      labels,
	}
}
