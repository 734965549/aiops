package huawei

// VPC 族网络资源原生只读采集（native-first N1 从 resource_client.go 迁出）：
// vpc/subnet/peering 走 vpc/v2 SDK，eip/bandwidth 走 eip/v2 SDK（与 VPC 共用 endpoint）。
// 分页审计结论（N1）：五个类型均为 marker 分页（游标=上一页末条 id），短页即拉到底；
// 截断探测内置——按 budget+1 拉取，超出 budget 判定 Truncated 并裁剪，见 §13.1。
// EIP/带宽/子网/对等连接的 ProviderRef 对齐 CES SYS.VPC 各 dim_name，见 docs/huawei-ces-sync-backlog.md 缺口4。

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	eip "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/eip/v2"
	eipmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/eip/v2/model"
	vpc "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/vpc/v2"
	vpcmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/vpc/v2/model"
)

// listVPC 列举 VPC。仅做原始发现与必要映射，不在 provider 层补充子网统计或其他增强。
func (c *ResourceClient) listVPC(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newVPCClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 2000))
	out := make([]domain.CloudResource, 0, budget+1)
	var marker *string
	for len(out) <= budget {
		req := &vpcmodel.ListVpcsRequest{
			Limit:               &pageLimit,
			Marker:              marker,
			EnterpriseProjectId: epFilterPtr(epID),
		}
		resp, err := callNativeListWithRetry(ctx, region, "vpc list vpcs page", func() (*vpcmodel.ListVpcsResponse, error) {
			return client.ListVpcs(req)
		})
		if err != nil {
			logResourceError(ctx, "vpc", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Vpcs == nil || len(*resp.Vpcs) == 0 {
			break
		}
		for _, v := range *resp.Vpcs {
			out = append(out, mapVPC(region, v, 0))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(*resp.Vpcs)) < pageLimit {
			break
		}
		last := (*resp.Vpcs)[len(*resp.Vpcs)-1].Id
		marker = &last
	}
	return trimNativeTypeResult(out, budget), nil
}

// listSubnet 列举子网。ProviderRef 取 subnet id（对齐 CES SYS.VPC dim_name=subnet_id）。
func (c *ResourceClient) listSubnet(ctx context.Context, cred AKSKCredential, projectID, region string, budget int) (NativeTypeResult, error) {
	client, err := newVPCClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 2000))
	out := make([]domain.CloudResource, 0, budget+1)
	var marker *string
	for len(out) <= budget {
		req := &vpcmodel.ListSubnetsRequest{
			Limit:  &pageLimit,
			Marker: marker,
		}
		resp, err := callNativeListWithRetry(ctx, region, "vpc list subnets page", func() (*vpcmodel.ListSubnetsResponse, error) {
			return client.ListSubnets(req)
		})
		if err != nil {
			logResourceError(ctx, "subnet", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Subnets == nil || len(*resp.Subnets) == 0 {
			break
		}
		for _, s := range *resp.Subnets {
			out = append(out, mapSubnet(region, s))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(*resp.Subnets)) < pageLimit {
			break
		}
		last := (*resp.Subnets)[len(*resp.Subnets)-1].Id
		if strings.TrimSpace(last) == "" {
			break
		}
		marker = &last
	}
	return trimNativeTypeResult(out, budget), nil
}

// listPeering 列举 VPC 对等连接。ProviderRef 取 peering id（对齐 CES dim_name=peering_id）。
func (c *ResourceClient) listPeering(ctx context.Context, cred AKSKCredential, projectID, region string, budget int) (NativeTypeResult, error) {
	client, err := newVPCClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 2000))
	out := make([]domain.CloudResource, 0, budget+1)
	var marker *string
	for len(out) <= budget {
		req := &vpcmodel.ListVpcPeeringsRequest{
			Limit:  &pageLimit,
			Marker: marker,
		}
		resp, err := callNativeListWithRetry(ctx, region, "vpc list peerings page", func() (*vpcmodel.ListVpcPeeringsResponse, error) {
			return client.ListVpcPeerings(req)
		})
		if err != nil {
			logResourceError(ctx, "peering", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Peerings == nil || len(*resp.Peerings) == 0 {
			break
		}
		for _, p := range *resp.Peerings {
			out = append(out, mapPeering(region, p))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(*resp.Peerings)) < pageLimit {
			break
		}
		last := (*resp.Peerings)[len(*resp.Peerings)-1].Id
		if strings.TrimSpace(last) == "" {
			break
		}
		marker = &last
	}
	return trimNativeTypeResult(out, budget), nil
}

// listEIP 列举弹性公网 IP。ProviderRef 取 publicip id（对齐 CES dim_name=publicip_id）。
func (c *ResourceClient) listEIP(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newEIPClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 2000))
	out := make([]domain.CloudResource, 0, budget+1)
	var marker *string
	for len(out) <= budget {
		req := &eipmodel.ListPublicipsRequest{
			Limit:               &pageLimit,
			Marker:              marker,
			EnterpriseProjectId: epFilterPtr(epID),
		}
		resp, err := callNativeListWithRetry(ctx, region, "eip list publicips page", func() (*eipmodel.ListPublicipsResponse, error) {
			return client.ListPublicips(req)
		})
		if err != nil {
			logResourceError(ctx, "eip", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Publicips == nil || len(*resp.Publicips) == 0 {
			break
		}
		for _, p := range *resp.Publicips {
			out = append(out, mapEIP(region, p))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(*resp.Publicips)) < pageLimit {
			break
		}
		last := ptrString((*resp.Publicips)[len(*resp.Publicips)-1].Id)
		if last == "" {
			break
		}
		marker = &last
	}
	return trimNativeTypeResult(out, budget), nil
}

// listBandwidth 列举共享带宽。ProviderRef 取 bandwidth id（对齐 CES dim_name=bandwidth_id）。
func (c *ResourceClient) listBandwidth(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newEIPClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 2000))
	out := make([]domain.CloudResource, 0, budget+1)
	var marker *string
	for len(out) <= budget {
		req := &eipmodel.ListBandwidthsRequest{
			Limit:               &pageLimit,
			Marker:              marker,
			EnterpriseProjectId: epFilterPtr(epID),
		}
		resp, err := callNativeListWithRetry(ctx, region, "bandwidth list bandwidths page", func() (*eipmodel.ListBandwidthsResponse, error) {
			return client.ListBandwidths(req)
		})
		if err != nil {
			logResourceError(ctx, "bandwidth", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Bandwidths == nil || len(*resp.Bandwidths) == 0 {
			break
		}
		for _, b := range *resp.Bandwidths {
			out = append(out, mapBandwidth(region, b))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(*resp.Bandwidths)) < pageLimit {
			break
		}
		last := ptrString((*resp.Bandwidths)[len(*resp.Bandwidths)-1].Id)
		if last == "" {
			break
		}
		marker = &last
	}
	return trimNativeTypeResult(out, budget), nil
}

func newVPCClient(cred AKSKCredential, projectID, region string) (*vpc.VpcClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("vpc", region)
	if err != nil {
		return nil, err
	}
	client := vpc.NewVpcClient(
		vpc.VpcClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei vpc client failed")
	}
	return client, nil
}

// newEIPClient 创建 EIP 客户端。华为云公网 EIP v2 API 与 VPC 共用 vpc.{region}.myhuaweicloud.com 域名，
// 故 endpoint 复用 vpc 服务名构造。
func newEIPClient(cred AKSKCredential, projectID, region string) (*eip.EipClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("vpc", region)
	if err != nil {
		return nil, err
	}
	client := eip.NewEipClient(
		eip.EipClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei eip client failed")
	}
	return client, nil
}
