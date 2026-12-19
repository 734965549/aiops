package huawei

// 本文件承载 EVS 原生只读采集：listEVS 分页遍历 + newEVSClient 构造。
// 分页审计结论（native-first N1）：offset/limit 分页（页上限 1000），短页即拉到底；
// 截断探测内置——按 budget+1 拉取，超出 budget 判定 Truncated 并裁剪，见 §13.1。

import (
	"context"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	evs "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/evs/v2"
	evsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/evs/v2/model"
)

func (c *ResourceClient) listEVS(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newEVSClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 1000))
	offset := int32(0)
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &evsmodel.ListVolumesRequest{
			Limit:               &pageLimit,
			Offset:              &offset,
			EnterpriseProjectId: epFilterPtr(epID),
		}
		resp, err := callNativeListWithRetry(ctx, region, "evs list volumes page", func() (*evsmodel.ListVolumesResponse, error) {
			return client.ListVolumes(req)
		})
		if err != nil {
			logResourceError(ctx, "evs", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Volumes == nil || len(*resp.Volumes) == 0 {
			break
		}
		for _, vol := range *resp.Volumes {
			out = append(out, mapEVSVolume(region, vol))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(*resp.Volumes)) < pageLimit {
			break
		}
		offset += pageLimit
	}
	return trimNativeTypeResult(out, budget), nil
}

func newEVSClient(cred AKSKCredential, projectID, region string) (*evs.EvsClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("evs", region)
	if err != nil {
		return nil, err
	}
	client := evs.NewEvsClient(
		evs.EvsClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei evs client failed")
	}
	return client, nil
}
