package huawei

// NAT 网关原生只读采集（批次 H3）。ProviderRef=网关 id，
// 与 CES SYS.NAT dim_name=nat_gateway_id 直接对齐。

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	nat "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/nat/v2"
	natmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/nat/v2/model"
)

func newNATClient(cred AKSKCredential, projectID, region string) (*nat.NatClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("nat", region)
	if err != nil {
		return nil, err
	}
	client := nat.NewNatClient(
		nat.NatClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei nat client failed")
	}
	return client, nil
}

// listNAT 列举 NAT 网关。分页审计结论（native-first N1）：marker 分页
// （游标=上一页末条网关 id），短页即拉到底；截断探测内置，见 §13.1。
func (c *ResourceClient) listNAT(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newNATClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 100))
	out := make([]domain.CloudResource, 0, budget+1)
	marker := ""
	for len(out) <= budget {
		req := &natmodel.ListNatGatewaysRequest{Limit: &pageLimit, EnterpriseProjectId: epFilterPtr(epID)}
		if marker != "" {
			req.Marker = &marker
		}
		resp, err := callNativeListWithRetry(ctx, region, "nat list gateways page", func() (*natmodel.ListNatGatewaysResponse, error) {
			return client.ListNatGateways(req)
		})
		if err != nil {
			logResourceError(ctx, "nat", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.NatGateways == nil || len(*resp.NatGateways) == 0 {
			break
		}
		gateways := *resp.NatGateways
		for _, gw := range gateways {
			out = append(out, mapNATGateway(region, gw))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(gateways)) < pageLimit {
			break
		}
		// marker 分页：以上一页末条 id 为游标。
		last := gateways[len(gateways)-1]
		if last.Id == nil || strings.TrimSpace(*last.Id) == "" {
			break
		}
		marker = strings.TrimSpace(*last.Id)
	}
	return trimNativeTypeResult(out, budget), nil
}

// mapNATGateway 已验证字段（SDK model_nat_gateway_response_body）：
// id/name/spec/status/router_id/internal_network_id/created_at/admin_state_up。
// spec 是规格枚举（1=经济型/2=小型/3=中型/4=大型），原样透出不做语义断言。
func mapNATGateway(region string, gw natmodel.NatGatewayResponseBody) domain.CloudResource {
	id := natStr(gw.Id)
	name := natStr(gw.Name)
	if name == "" {
		name = id
	}
	labels := map[string]string{}
	if gw.Spec != nil {
		if v := strings.TrimSpace(gw.Spec.Value()); v != "" {
			labels["spec"] = v
		}
	}
	if gw.Status != nil {
		if v := strings.TrimSpace(gw.Status.Value()); v != "" {
			labels["status"] = v
		}
	}
	if v := natStr(gw.RouterId); v != "" {
		labels["router_id"] = v
	}
	if v := natStr(gw.InternalNetworkId); v != "" {
		labels["internal_network_id"] = v
	}
	if gw.AdminStateUp != nil {
		if *gw.AdminStateUp {
			labels["admin_state_up"] = "true"
		} else {
			labels["admin_state_up"] = "false"
		}
	}
	if gw.CreatedAt != nil {
		labels["created_at"] = gw.CreatedAt.String()
	}
	status := ""
	if gw.Status != nil {
		status = strings.TrimSpace(gw.Status.Value())
	}
	return domain.CloudResource{
		ResourceID:  "nat-" + id,
		Name:        name,
		Type:        "nat",
		Region:      region,
		Status:      status,
		ProviderRef: id,
		Labels:      labels,
	}
}

func natStr(v *string) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(*v)
}
