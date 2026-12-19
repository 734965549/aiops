package huawei

// VPC 终端节点原生只读采集（批次 H3）。ProviderRef=终端节点 id，
// 与 CES SYS.VPCEP dim_name=vpcep_id 直接对齐。

import (
	"context"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	vpcep "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/vpcep/v1"
	vpcepmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/vpcep/v1/model"
)

func newVPCEPClient(cred AKSKCredential, projectID, region string) (*vpcep.VpcepClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("vpcep", region)
	if err != nil {
		return nil, err
	}
	client := vpcep.NewVpcepClient(
		vpcep.VpcepClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei vpcep client failed")
	}
	return client, nil
}

// listVPCEP 列举 VPC 终端节点。分页审计结论（native-first N1）：offset/limit 分页
// （页上限 100），短页即拉到底；截断探测内置，见 §13.1。
func (c *ResourceClient) listVPCEP(ctx context.Context, cred AKSKCredential, projectID, region string, budget int) (NativeTypeResult, error) {
	client, err := newVPCEPClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 100))
	offset := int32(0)
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &vpcepmodel.ListEndpointsRequest{Limit: &pageLimit, Offset: &offset}
		resp, err := callNativeListWithRetry(ctx, region, "vpcep list endpoints page", func() (*vpcepmodel.ListEndpointsResponse, error) {
			return client.ListEndpoints(req)
		})
		if err != nil {
			logResourceError(ctx, "vpcep", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Endpoints == nil || len(*resp.Endpoints) == 0 {
			break
		}
		endpoints := *resp.Endpoints
		for _, ep := range endpoints {
			out = append(out, mapVPCEndpoint(region, ep))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(endpoints)) < pageLimit {
			break
		}
		offset += pageLimit
	}
	return trimNativeTypeResult(out, budget), nil
}

// mapVPCEndpoint 已验证字段（SDK model_endpoint_response_body）：
// id/service_type/status/vpc_id/created_at。终端节点名称字段在列举响应中
// 不存在（仅描述），Name 回落 id——不虚构名称。
func mapVPCEndpoint(region string, ep vpcepmodel.EndpointResponseBody) domain.CloudResource {
	id := natStr(ep.Id)
	labels := map[string]string{}
	if v := natStr(ep.ServiceType); v != "" {
		labels["service_type"] = v
	}
	if v := natStr(ep.Status); v != "" {
		labels["status"] = v
	}
	if v := natStr(ep.VpcId); v != "" {
		labels["vpc_id"] = v
	}
	if ep.CreatedAt != nil {
		labels["created_at"] = ep.CreatedAt.String()
	}
	return domain.CloudResource{
		ResourceID:  "vpcep-" + id,
		Name:        id,
		Type:        "vpcep",
		Region:      region,
		Status:      natStr(ep.Status),
		ProviderRef: id,
		Labels:      labels,
	}
}
