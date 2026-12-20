package huawei

// VPN 网关与连接原生只读采集，cloud_resource_type 统一为 vpn。
// 网关与连接是独立子查询：任一失败不阻断另一个，失败 scope 记 warning 且结果标 Partial；
// 两者都失败才返回错误。ProviderRef 使用各类资源自身的稳定 id。

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	vpn "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/vpn/v5"
	vpnmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/vpn/v5/model"
)

func newVPNClient(cred AKSKCredential, projectID, region string) (*vpn.VpnClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("vpn", region)
	if err != nil {
		return nil, err
	}
	client := vpn.NewVpnClient(
		vpn.VpnClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei vpn client failed")
	}
	return client, nil
}

func (c *ResourceClient) listVPN(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	gatewayRes, gatewayErr := c.listVPNGateways(ctx, cred, projectID, region, budget, epID)
	connectionRes, connectionErr := c.listVPNConnections(ctx, cred, projectID, region, budget, epID)
	if gatewayErr != nil && connectionErr != nil {
		return NativeTypeResult{}, gatewayErr
	}
	result := NativeTypeResult{}
	if gatewayErr != nil {
		result.Warnings = append(result.Warnings, "vpn.gateway")
		result.Partial = true
	} else {
		result.Resources = append(result.Resources, gatewayRes.Resources...)
		result.Truncated = result.Truncated || gatewayRes.Truncated
	}
	if connectionErr != nil {
		result.Warnings = append(result.Warnings, "vpn.connection")
		result.Partial = true
	} else {
		result.Resources = append(result.Resources, connectionRes.Resources...)
		result.Truncated = result.Truncated || connectionRes.Truncated
	}
	if len(result.Resources) > budget {
		result.Resources = result.Resources[:budget]
		result.Truncated = true
	}
	return result, nil
}

// listVPNGateways 列举 VPN 网关。v5 ListVgws 无分页参数，服务端一次返回可见网关；
// 若超过 budget 仍按统一截断语义处理。
func (c *ResourceClient) listVPNGateways(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newVPNClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	req := &vpnmodel.ListVgwsRequest{EnterpriseProjectId: epFilterListPtr(epID)}
	resp, err := callNativeListWithRetry(ctx, region, "vpn list gateways", func() (*vpnmodel.ListVgwsResponse, error) {
		return client.ListVgws(req)
	})
	if err != nil {
		logResourceError(ctx, "vpn.gateway", region, err)
		return NativeTypeResult{}, mapHuaweiAPIError(err)
	}
	out := make([]domain.CloudResource, 0, budget+1)
	if resp != nil && resp.VpnGateways != nil {
		for _, gateway := range *resp.VpnGateways {
			out = append(out, mapVPNGateway(region, gateway))
			if len(out) > budget {
				break
			}
		}
	}
	return trimNativeTypeResult(out, budget), nil
}

// listVPNConnections 列举 VPN 连接。分页审计：limit/marker（页上限 2000），
// next_marker 为空即最后一页；截断探测内置，见 §13.1。
func (c *ResourceClient) listVPNConnections(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newVPNClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 2000))
	marker := ""
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &vpnmodel.ListVpnConnectionsRequest{
			Limit:               &pageLimit,
			EnterpriseProjectId: epFilterListPtr(epID),
		}
		if marker != "" {
			req.Marker = &marker
		}
		resp, err := callNativeListWithRetry(ctx, region, "vpn list connections page", func() (*vpnmodel.ListVpnConnectionsResponse, error) {
			return client.ListVpnConnections(req)
		})
		if err != nil {
			logResourceError(ctx, "vpn.connection", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.VpnConnections == nil || len(*resp.VpnConnections) == 0 {
			break
		}
		connections := *resp.VpnConnections
		for _, conn := range connections {
			out = append(out, mapVPNConnection(region, conn))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(connections)) < pageLimit {
			break
		}
		if resp.PageInfo == nil || trimStringPtr(resp.PageInfo.NextMarker) == "" {
			break
		}
		marker = trimStringPtr(resp.PageInfo.NextMarker)
	}
	return trimNativeTypeResult(out, budget), nil
}

func mapVPNGateway(region string, gateway vpnmodel.ResponseVpnGateway) domain.CloudResource {
	id := trimStringPtr(gateway.Id)
	name := firstNonEmpty(trimStringPtr(gateway.Name), id)
	labels := map[string]string{"kind": "vpn_gateway"}
	if v := trimStringPtr(gateway.VpcId); v != "" {
		labels["vpc_id"] = v
	}
	if v := trimStringPtr(gateway.AccessVpcId); v != "" {
		labels["access_vpc_id"] = v
	}
	if v := trimStringPtr(gateway.AccessSubnetId); v != "" {
		labels["access_subnet_id"] = v
	}
	if v := trimStringPtr(gateway.ConnectSubnet); v != "" {
		labels["connect_subnet"] = v
	}
	if v := trimStringPtr(gateway.ErId); v != "" {
		labels["er_id"] = v
	}
	if v := trimStringPtr(gateway.ErAttachmentId); v != "" {
		labels["er_attachment_id"] = v
	}
	if v := joinStringPtrList(gateway.LocalSubnets); v != "" {
		labels["local_subnets"] = v
	}
	if v := trimStringPtr(gateway.Flavor); v != "" {
		labels["flavor"] = v
	}
	if gateway.AttachmentType != nil {
		if v := strings.TrimSpace(gateway.AttachmentType.Value()); v != "" {
			labels["attachment_type"] = v
		}
	}
	if gateway.NetworkType != nil {
		if v := strings.TrimSpace(gateway.NetworkType.Value()); v != "" {
			labels["network_type"] = v
		}
	}
	putVPNEipLabels(labels, "eip1", gateway.Eip1)
	putVPNEipLabels(labels, "eip2", gateway.Eip2)
	if v := trimStringPtr(gateway.EnterpriseProjectId); v != "" {
		labels["enterprise_project_id"] = v
	}
	if v := sdkTimeLabel(gateway.CreatedAt); v != "" {
		labels["created_at"] = v
	}
	if v := sdkTimeLabel(gateway.UpdatedAt); v != "" {
		labels["updated_at"] = v
	}
	return domain.CloudResource{
		ResourceID:  "vpn-gateway-" + id,
		Name:        name,
		Type:        "vpn",
		Region:      region,
		Status:      trimStringPtr(gateway.Status),
		ProviderRef: id,
		Labels:      labels,
	}
}

func putVPNEipLabels(labels map[string]string, prefix string, eip *vpnmodel.ResponseEip) {
	if eip == nil {
		return
	}
	if v := trimStringPtr(eip.Id); v != "" {
		labels[prefix+"_id"] = v
	}
	if v := trimStringPtr(eip.IpAddress); v != "" {
		labels[prefix+"_address"] = v
	}
	if v := trimStringPtr(eip.BandwidthId); v != "" {
		labels[prefix+"_bandwidth_id"] = v
	}
}

func mapVPNConnection(region string, conn vpnmodel.ResponseVpnConnection) domain.CloudResource {
	id := trimStringPtr(conn.Id)
	name := firstNonEmpty(trimStringPtr(conn.Name), id)
	labels := map[string]string{"kind": "vpn_connection"}
	if v := trimStringPtr(conn.VgwId); v != "" {
		labels["vgw_id"] = v
	}
	if v := trimStringPtr(conn.VgwIp); v != "" {
		labels["vgw_ip"] = v
	}
	if v := trimStringPtr(conn.CgwId); v != "" {
		labels["cgw_id"] = v
	}
	if v := joinStringPtrList(conn.PeerSubnets); v != "" {
		labels["peer_subnets"] = v
	}
	if conn.Style != nil {
		if v := strings.TrimSpace(conn.Style.Value()); v != "" {
			labels["style"] = v
		}
	}
	if v := trimStringPtr(conn.EnterpriseProjectId); v != "" {
		labels["enterprise_project_id"] = v
	}
	if v := trimStringPtr(conn.CreatedAt); v != "" {
		labels["created_at"] = v
	}
	if v := trimStringPtr(conn.UpdatedAt); v != "" {
		labels["updated_at"] = v
	}
	return domain.CloudResource{
		ResourceID:  "vpn-connection-" + id,
		Name:        name,
		Type:        "vpn",
		Region:      region,
		Status:      trimStringPtr(conn.Status),
		ProviderRef: id,
		Labels:      labels,
	}
}
