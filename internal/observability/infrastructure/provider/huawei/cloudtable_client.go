package huawei

// CloudTable 集群原生只读采集。ProviderRef=集群 id。
// 该 API 无 EP 请求参数；EP 过滤使用响应 eps_id 在客户端完成。

import (
	"context"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	cloudtable "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/cloudtable/v2"
	cloudtablemodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/cloudtable/v2/model"
)

func newCloudTableClient(cred AKSKCredential, projectID, region string) (*cloudtable.CloudTableClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("cloudtable", region)
	if err != nil {
		return nil, err
	}
	client := cloudtable.NewCloudTableClient(
		cloudtable.CloudTableClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei cloudtable client failed")
	}
	return client, nil
}

// listCloudTable 列举 CloudTable 集群。分页审计：offset/limit，短页即拉到底；
// 截断探测内置，见 §13.1。
func (c *ResourceClient) listCloudTable(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newCloudTableClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 100))
	offset := int32(0)
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &cloudtablemodel.ListClustersRequest{Offset: &offset, Limit: &pageLimit}
		resp, err := callNativeListWithRetry(ctx, region, "cloudtable list clusters page", func() (*cloudtablemodel.ListClustersResponse, error) {
			return client.ListClusters(req)
		})
		if err != nil {
			logResourceError(ctx, "cloudtable", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Clusters == nil || len(*resp.Clusters) == 0 {
			break
		}
		clusters := *resp.Clusters
		for _, cluster := range clusters {
			if !epClientSideMatch(trimStringPtr(cluster.EpsId), epID) {
				continue
			}
			out = append(out, mapCloudTableCluster(region, cluster))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(clusters)) < pageLimit {
			break
		}
		offset += int32(len(clusters))
	}
	return trimNativeTypeResult(out, budget), nil
}

func mapCloudTableCluster(region string, cluster cloudtablemodel.ClusterDetail) domain.CloudResource {
	id := trimStringPtr(cluster.ClusterId)
	name := firstNonEmpty(trimStringPtr(cluster.ClusterName), id)
	labels := map[string]string{}
	if v := trimStringPtr(cluster.ClusterType); v != "" {
		labels["cluster_type"] = v
	}
	if v := trimStringPtr(cluster.CkDeployMode); v != "" {
		labels["ck_deploy_mode"] = v
	}
	if v := trimStringPtr(cluster.DataNodeNum); v != "" {
		labels["data_node_num"] = v
	}
	if v := trimStringPtr(cluster.ControlNodeNum); v != "" {
		labels["control_node_num"] = v
	}
	if v := trimStringPtr(cluster.DataFlavor); v != "" {
		labels["data_flavor"] = v
	}
	if v := trimStringPtr(cluster.AzCode); v != "" {
		labels["availability_zone"] = v
	}
	if v := trimStringPtr(cluster.EpsId); v != "" {
		labels["enterprise_project_id"] = v
	}
	if v := trimStringPtr(cluster.Created); v != "" {
		labels["created_at"] = v
	}
	return domain.CloudResource{
		ResourceID:  "cloudtable-" + id,
		Name:        name,
		Type:        "cloudtable",
		Region:      region,
		Status:      trimStringPtr(cluster.Status),
		ProviderRef: id,
		Labels:      labels,
	}
}
