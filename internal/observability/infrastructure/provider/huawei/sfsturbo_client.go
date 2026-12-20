package huawei

// SFS Turbo 文件系统原生只读采集。ProviderRef=文件系统 id。
// 该 API 无 EP 请求参数；EP 过滤使用响应 enterprise_project_id 在客户端完成。

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	sfsturbo "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/sfsturbo/v1"
	sfsturbomodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/sfsturbo/v1/model"
)

func newSFSTurboClient(cred AKSKCredential, projectID, region string) (*sfsturbo.SFSTurboClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("sfs-turbo", region)
	if err != nil {
		return nil, err
	}
	client := sfsturbo.NewSFSTurboClient(
		sfsturbo.SFSTurboClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei sfsturbo client failed")
	}
	return client, nil
}

// listSFSTurbo 列举 SFS Turbo 文件系统。分页审计（2026-12-20 真实账号实证修订）：
// 文档声明 limit 取值 0~2000、缺省 1000，但真实账号网关对显式 limit=1000 稳定返回
// `APIGW.0106 Invalid query parameter: limit, too large`（HTTP 400）；用户真机探针
// 不传 limit 时接口正常返回。因此请求**不携带 limit**（服务端按缺省页大小返回），
// 首页也不携带 offset（与已验证探针形状一致）；翻页终止改用响应 count 总数 +
// 空页双保险，不再依赖短页判定（页大小未知时短页无从谈起）。截断探测内置，见 §13.1。
func (c *ResourceClient) listSFSTurbo(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newSFSTurboClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	offset := int32(0)
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &sfsturbomodel.ListSharesRequest{
			ContentType: "application/json",
		}
		if offset > 0 {
			req.Offset = &offset
		}
		resp, err := callNativeListWithRetry(ctx, region, "sfsturbo list shares page", func() (*sfsturbomodel.ListSharesResponse, error) {
			return client.ListShares(req)
		})
		if err != nil {
			logResourceError(ctx, "sfsturbo", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Shares == nil || len(*resp.Shares) == 0 {
			break
		}
		shares := *resp.Shares
		for _, share := range shares {
			if !epClientSideMatch(trimStringPtr(share.EnterpriseProjectId), epID) {
				continue
			}
			out = append(out, mapSFSTurboShare(region, share))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget {
			break
		}
		offset += int32(len(shares))
		if resp.Count != nil && offset >= *resp.Count {
			break
		}
	}
	return trimNativeTypeResult(out, budget), nil
}

// mapSFSTurboShare 已验证字段（SDK model_share_info）：id/name/status/region/
// vpc_id/subnet_id/share_proto/size/share_type/enterprise_project_id/tags。
func mapSFSTurboShare(region string, share sfsturbomodel.ShareInfo) domain.CloudResource {
	id := trimStringPtr(share.Id)
	name := firstNonEmpty(trimStringPtr(share.Name), id)
	labels := map[string]string{}
	if v := trimStringPtr(share.VpcId); v != "" {
		labels["vpc_id"] = v
	}
	if v := trimStringPtr(share.SubnetId); v != "" {
		labels["subnet_id"] = v
	}
	if v := trimStringPtr(share.SecurityGroupId); v != "" {
		labels["security_group_id"] = v
	}
	if v := trimStringPtr(share.ShareProto); v != "" {
		labels["share_proto"] = v
	}
	if v := trimStringPtr(share.ShareType); v != "" {
		labels["share_type"] = v
	}
	if v := trimStringPtr(share.Size); v != "" {
		labels["size_gb"] = v
	}
	if v := trimStringPtr(share.AvailCapacity); v != "" {
		labels["avail_capacity_gb"] = v
	}
	if v := trimStringPtr(share.AvailabilityZone); v != "" {
		labels["availability_zone"] = v
	}
	if v := trimStringPtr(share.EnterpriseProjectId); v != "" {
		labels["enterprise_project_id"] = v
	}
	if share.PayModel != nil {
		if v := strings.TrimSpace(share.PayModel.Value()); v != "" {
			labels["pay_model"] = v
		}
	}
	if v := sdkTimeLabel(share.CreatedAt); v != "" {
		labels["created_at"] = v
	}
	return domain.CloudResource{
		ResourceID:  "sfsturbo-" + id,
		Name:        name,
		Type:        "sfsturbo",
		Region:      region,
		Status:      trimStringPtr(share.Status),
		ProviderRef: id,
		Labels:      labels,
	}
}
