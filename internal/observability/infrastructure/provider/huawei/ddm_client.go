package huawei

// DDM 分布式数据库中间件实例原生只读采集。ProviderRef=实例 id。
// 该 API 无 EP 请求参数；EP 过滤使用响应 enterprise_project_id 在客户端完成。

import (
	"context"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	ddm "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/ddm/v1"
	ddmmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/ddm/v1/model"
)

func newDDMClient(cred AKSKCredential, projectID, region string) (*ddm.DdmClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("ddm", region)
	if err != nil {
		return nil, err
	}
	client := ddm.NewDdmClient(
		ddm.DdmClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei ddm client failed")
	}
	return client, nil
}

// listDDM 列举 DDM 实例。分页审计：offset/limit（页上限 128），短页即拉到底；
// 截断探测内置，见 §13.1。
func (c *ResourceClient) listDDM(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newDDMClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 128))
	offset := int32(0)
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &ddmmodel.ListDdmsRequest{Offset: &offset, Limit: &pageLimit}
		resp, err := callNativeListWithRetry(ctx, region, "ddm list instances page", func() (*ddmmodel.ListDdmsResponse, error) {
			return client.ListDdms(req)
		})
		if err != nil {
			logResourceError(ctx, "ddm", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Instances == nil || len(*resp.Instances) == 0 {
			break
		}
		instances := *resp.Instances
		for _, inst := range instances {
			if !epClientSideMatch(trimStringPtr(inst.EnterpriseProjectId), epID) {
				continue
			}
			out = append(out, mapDDMInstance(region, inst))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(instances)) < pageLimit {
			break
		}
		offset += int32(len(instances))
	}
	return trimNativeTypeResult(out, budget), nil
}

func mapDDMInstance(region string, inst ddmmodel.CustomerInstanceVo) domain.CloudResource {
	id := trimStringPtr(inst.Id)
	name := firstNonEmpty(trimStringPtr(inst.Name), id)
	labels := map[string]string{}
	if v := trimStringPtr(inst.VpcId); v != "" {
		labels["vpc_id"] = v
	}
	if v := trimStringPtr(inst.SubnetId); v != "" {
		labels["subnet_id"] = v
	}
	if v := trimStringPtr(inst.SecurityGroupId); v != "" {
		labels["security_group_id"] = v
	}
	if v := trimStringPtr(inst.AvailableZone); v != "" {
		labels["availability_zone"] = v
	}
	if v := trimStringPtr(inst.AccessIp); v != "" {
		labels["access_ip"] = v
	}
	if v := trimStringPtr(inst.AccessPort); v != "" {
		labels["access_port"] = v
	}
	if v := trimStringPtr(inst.EngineVersion); v != "" {
		labels["engine_version"] = v
	}
	if v := trimStringPtr(inst.FlavorRef); v != "" {
		labels["flavor_ref"] = v
	}
	if inst.NodeCount != nil {
		labels["node_count"] = int32PtrLabel(inst.NodeCount)
	}
	if v := trimStringPtr(inst.EnterpriseProjectId); v != "" {
		labels["enterprise_project_id"] = v
	}
	if v := trimStringPtr(inst.Updated); v != "" {
		labels["updated_at"] = v
	}
	return domain.CloudResource{
		ResourceID:  "ddm-" + id,
		Name:        name,
		Type:        "ddm",
		Region:      region,
		Status:      trimStringPtr(inst.Status),
		ProviderRef: id,
		Labels:      labels,
	}
}
