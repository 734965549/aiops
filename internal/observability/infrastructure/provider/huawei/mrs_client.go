package huawei

// MRS 集群原生只读采集。ProviderRef=集群 id。
// clusterState 固定为 existing：资产清单不采集已删除/订单处理中等历史集群。

import (
	"context"
	"strconv"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	mrs "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/mrs/v1"
	mrsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/mrs/v1/model"
)

func newMRSClient(cred AKSKCredential, projectID, region string) (*mrs.MrsClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("mrs", region)
	if err != nil {
		return nil, err
	}
	client := mrs.NewMrsClient(
		mrs.MrsClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei mrs client failed")
	}
	return client, nil
}

// listMRS 列举 MRS 集群。分页审计：currentPage/pageSize 均为字符串且页码从 1 开始，
// 短页即拉到底；截断探测内置，见 §13.1。
func (c *ResourceClient) listMRS(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newMRSClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := min(budget+1, 100)
	currentPage := 1
	clusterState := "existing"
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		pageSize := strconv.Itoa(pageLimit)
		page := strconv.Itoa(currentPage)
		req := &mrsmodel.ListClustersRequest{
			PageSize:            &pageSize,
			CurrentPage:         &page,
			ClusterState:        &clusterState,
			EnterpriseProjectId: epFilterPtr(epID),
		}
		resp, err := callNativeListWithRetry(ctx, region, "mrs list clusters page", func() (*mrsmodel.ListClustersResponse, error) {
			return client.ListClusters(req)
		})
		if err != nil {
			logResourceError(ctx, "mrs", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Clusters == nil || len(*resp.Clusters) == 0 {
			break
		}
		clusters := *resp.Clusters
		for _, cluster := range clusters {
			out = append(out, mapMRSCluster(region, cluster))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || len(clusters) < pageLimit {
			break
		}
		currentPage++
	}
	return trimNativeTypeResult(out, budget), nil
}

func mapMRSCluster(region string, cluster mrsmodel.Cluster) domain.CloudResource {
	id := trimStringPtr(cluster.ClusterId)
	name := firstNonEmpty(trimStringPtr(cluster.ClusterName), id)
	labels := map[string]string{}
	if v := trimStringPtr(cluster.VpcId); v != "" {
		labels["vpc_id"] = v
	}
	if v := trimStringPtr(cluster.SubnetId); v != "" {
		labels["subnet_id"] = v
	}
	if v := trimStringPtr(cluster.TotalNodeNum); v != "" {
		labels["total_node_num"] = v
	}
	if v := trimStringPtr(cluster.MasterNodeNum); v != "" {
		labels["master_node_num"] = v
	}
	if v := trimStringPtr(cluster.CoreNodeNum); v != "" {
		labels["core_node_num"] = v
	}
	if v := trimStringPtr(cluster.ClusterVersion); v != "" {
		labels["cluster_version"] = v
	}
	if v := trimStringPtr(cluster.DataCenter); v != "" {
		labels["data_center"] = v
	}
	if v := trimStringPtr(cluster.AvailabilityZoneId); v != "" {
		labels["availability_zone"] = v
	}
	if v := trimStringPtr(cluster.EnterpriseProjectId); v != "" {
		labels["enterprise_project_id"] = v
	}
	if v := trimStringPtr(cluster.CreateAt); v != "" {
		labels["created_at"] = v
	}
	if v := trimStringPtr(cluster.UpdateAt); v != "" {
		labels["updated_at"] = v
	}
	return domain.CloudResource{
		ResourceID:  "mrs-" + id,
		Name:        name,
		Type:        "mrs",
		Region:      region,
		Status:      trimStringPtr(cluster.ClusterState),
		ProviderRef: id,
		Labels:      labels,
	}
}
