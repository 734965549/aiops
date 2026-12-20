package huawei

// GaussDB openGauss 实例原生只读采集。ProviderRef=实例 id。
// 该 API 无 EP 请求参数；EP 过滤使用响应 enterprise_project_id 在客户端完成。

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	opengauss "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/gaussdbforopengauss/v3"
	opengaussmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/gaussdbforopengauss/v3/model"
)

func newGaussDBOpenGaussClient(cred AKSKCredential, projectID, region string) (*opengauss.GaussDBforopenGaussClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("gaussdb-opengauss", region)
	if err != nil {
		return nil, err
	}
	client := opengauss.NewGaussDBforopenGaussClient(
		opengauss.GaussDBforopenGaussClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei gaussdb opengauss client failed")
	}
	return client, nil
}

// listGaussDBOpenGauss 列举 GaussDB openGauss 实例。分页审计：offset/limit
// （页上限 100），短页即拉到底；截断探测内置，见 §13.1。
func (c *ResourceClient) listGaussDBOpenGauss(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newGaussDBOpenGaussClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 100))
	offset := int32(0)
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &opengaussmodel.ListInstancesRequest{Offset: &offset, Limit: &pageLimit}
		resp, err := callNativeListWithRetry(ctx, region, "gaussdb opengauss list instances page", func() (*opengaussmodel.ListInstancesResponse, error) {
			return client.ListInstances(req)
		})
		if err != nil {
			logResourceError(ctx, "gaussdb_opengauss", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Instances == nil || len(*resp.Instances) == 0 {
			break
		}
		instances := *resp.Instances
		for _, inst := range instances {
			if !epClientSideMatch(strings.TrimSpace(inst.EnterpriseProjectId), epID) {
				continue
			}
			out = append(out, mapGaussDBOpenGaussInstance(region, inst))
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

func mapGaussDBOpenGaussInstance(region string, inst opengaussmodel.ListInstanceResponse) domain.CloudResource {
	id := strings.TrimSpace(inst.Id)
	name := firstNonEmpty(strings.TrimSpace(inst.Name), id)
	labels := map[string]string{}
	if v := strings.TrimSpace(inst.VpcId); v != "" {
		labels["vpc_id"] = v
	}
	if v := strings.TrimSpace(inst.SubnetId); v != "" {
		labels["subnet_id"] = v
	}
	if v := strings.TrimSpace(inst.SecurityGroupId); v != "" {
		labels["security_group_id"] = v
	}
	if v := strings.TrimSpace(inst.Type); v != "" {
		labels["instance_type"] = v
	}
	if v := strings.TrimSpace(inst.InstanceMode); v != "" {
		labels["instance_mode"] = v
	}
	if inst.Port != 0 {
		labels["port"] = int32Label(inst.Port)
	}
	if v := strings.TrimSpace(inst.FlavorRef); v != "" {
		labels["flavor_ref"] = v
	}
	if v := joinStrings(inst.PrivateIps); v != "" {
		labels["private_ips"] = v
	}
	if v := joinStrings(inst.PublicIps); v != "" {
		labels["public_ips"] = v
	}
	if inst.Datastore != nil {
		if v := strings.TrimSpace(inst.Datastore.Type); v != "" {
			labels["datastore_type"] = v
		}
		if v := strings.TrimSpace(inst.Datastore.Version); v != "" {
			labels["datastore_version"] = v
		}
	}
	if v := strings.TrimSpace(inst.EnterpriseProjectId); v != "" {
		labels["enterprise_project_id"] = v
	}
	if v := strings.TrimSpace(inst.Created); v != "" {
		labels["created_at"] = v
	}
	if v := strings.TrimSpace(inst.Updated); v != "" {
		labels["updated_at"] = v
	}
	return domain.CloudResource{
		ResourceID:  "gaussdb-opengauss-" + id,
		Name:        name,
		Type:        "gaussdb_opengauss",
		Region:      region,
		Status:      strings.TrimSpace(inst.Status),
		ProviderRef: id,
		Labels:      labels,
	}
}
