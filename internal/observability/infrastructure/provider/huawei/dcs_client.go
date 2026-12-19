package huawei

// DCS 缓存实例原生只读采集（native-first N1 从 resource_client.go 迁出）。
// 分页审计结论（N1）：offset/limit 分页（页上限 1000），短页即拉到底；
// 截断探测内置——按 budget+1 拉取，超出 budget 判定 Truncated 并裁剪，见 §13.1。
// 见 ops/huawei-ces-sync-contract.md §8.2 DCS 增强。

import (
	"context"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	dcs "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/dcs/v2"
	dcsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/dcs/v2/model"
)

func (c *ResourceClient) listDCS(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newDCSClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 1000))
	offset := int32(0)
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &dcsmodel.ListInstancesRequest{
			Limit:  &pageLimit,
			Offset: &offset,
		}
		resp, err := callNativeListWithRetry(ctx, region, "dcs list instances page", func() (*dcsmodel.ListInstancesResponse, error) {
			return client.ListInstances(req)
		})
		if err != nil {
			logResourceError(ctx, "dcs", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Instances == nil || len(*resp.Instances) == 0 {
			break
		}
		for _, inst := range *resp.Instances {
			// N4b：SDK 请求无 EP 参数，客户端过滤——预算按命中行计额，翻页按原始页推进。
			if !epClientSideMatch(ptrString(inst.EnterpriseProjectId), epID) {
				continue
			}
			out = append(out, mapDCSInstance(region, inst))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(*resp.Instances)) < pageLimit {
			break
		}
		offset += pageLimit
	}
	return trimNativeTypeResult(out, budget), nil
}

func newDCSClient(cred AKSKCredential, projectID, region string) (*dcs.DcsClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("dcs", region)
	if err != nil {
		return nil, err
	}
	client := dcs.NewDcsClient(
		dcs.DcsClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei dcs client failed")
	}
	return client, nil
}
