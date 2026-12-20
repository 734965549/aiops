package huawei

// ER 企业路由器原生只读采集。ProviderRef=路由器 id。
// EP 过滤使用服务端 enterprise_project_id 数组参数。

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	er "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/er/v3"
	ermodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/er/v3/model"
)

func newERClient(cred AKSKCredential, projectID, region string) (*er.ErClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("er", region)
	if err != nil {
		return nil, err
	}
	client := er.NewErClient(
		er.ErClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei er client failed")
	}
	return client, nil
}

// listER 列举企业路由器。分页审计：limit/marker，next_marker 为空即最后一页；
// 截断探测内置，见 §13.1。
func (c *ResourceClient) listER(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newERClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 2000))
	marker := ""
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &ermodel.ListEnterpriseRoutersRequest{
			Limit:               &pageLimit,
			EnterpriseProjectId: epFilterListPtr(epID),
		}
		if marker != "" {
			req.Marker = &marker
		}
		resp, err := callNativeListWithRetry(ctx, region, "er list enterprise routers page", func() (*ermodel.ListEnterpriseRoutersResponse, error) {
			return client.ListEnterpriseRouters(req)
		})
		if err != nil {
			logResourceError(ctx, "er", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Instances == nil || len(*resp.Instances) == 0 {
			break
		}
		instances := *resp.Instances
		for _, inst := range instances {
			out = append(out, mapEnterpriseRouter(region, inst))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(instances)) < pageLimit {
			break
		}
		if resp.PageInfo == nil || trimStringPtr(resp.PageInfo.NextMarker) == "" {
			break
		}
		marker = trimStringPtr(resp.PageInfo.NextMarker)
	}
	return trimNativeTypeResult(out, budget), nil
}

func mapEnterpriseRouter(region string, inst ermodel.EnterpriseRouter) domain.CloudResource {
	id := strings.TrimSpace(inst.Id)
	name := firstNonEmpty(strings.TrimSpace(inst.Name), id)
	labels := map[string]string{}
	if inst.Asn != 0 {
		labels["asn"] = int64Label(inst.Asn)
	}
	if v := trimStringPtr(inst.EnterpriseProjectId); v != "" {
		labels["enterprise_project_id"] = v
	}
	if v := joinStrings(inst.AvailabilityZoneIds); v != "" {
		labels["availability_zone_ids"] = v
	}
	if v := trimStringPtr(inst.ChargeMode); v != "" {
		labels["charge_mode"] = v
	}
	if v := trimStringPtr(inst.DefaultAssociationRouteTableId); v != "" {
		labels["default_association_route_table_id"] = v
	}
	if v := trimStringPtr(inst.DefaultPropagationRouteTableId); v != "" {
		labels["default_propagation_route_table_id"] = v
	}
	if v := sdkTimeLabel(inst.CreatedAt); v != "" {
		labels["created_at"] = v
	}
	if v := sdkTimeLabel(inst.UpdatedAt); v != "" {
		labels["updated_at"] = v
	}
	return domain.CloudResource{
		ResourceID:  "er-" + id,
		Name:        name,
		Type:        "er",
		Region:      region,
		Status:      strings.TrimSpace(inst.State),
		ProviderRef: id,
		Labels:      labels,
	}
}
