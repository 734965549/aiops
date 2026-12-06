package huawei

// 本文件承载 EVS 原生只读采集：listEVS 分页遍历 + newEVSClient 构造。
// 从 resource_client.go 迁出（H2：该文件已达架构基线上限，按类型拆分是既定方向）。

import (
	"context"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	evs "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/evs/v2"
	evsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/evs/v2/model"
)

func (c *ResourceClient) listEVS(ctx context.Context, cred AKSKCredential, projectID, region string, limit int) ([]domain.CloudResource, error) {
	client, err := newEVSClient(cred, projectID, region)
	if err != nil {
		return nil, err
	}
	pageLimit := int32(min(limit, 1000))
	offset := int32(0)
	out := make([]domain.CloudResource, 0, limit)
	for len(out) < limit {
		req := &evsmodel.ListVolumesRequest{
			Limit:  &pageLimit,
			Offset: &offset,
		}
		resp, err := client.ListVolumes(req)
		if err != nil {
			logResourceError(ctx, "evs", region, err)
			return nil, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Volumes == nil || len(*resp.Volumes) == 0 {
			break
		}
		for _, vol := range *resp.Volumes {
			out = append(out, mapEVSVolume(region, vol))
			if len(out) >= limit {
				break
			}
		}
		if int32(len(*resp.Volumes)) < pageLimit {
			break
		}
		offset += pageLimit
	}
	return out, nil
}

func newEVSClient(cred AKSKCredential, projectID, region string) (*evs.EvsClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := buildEndpoint("evs", region)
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
