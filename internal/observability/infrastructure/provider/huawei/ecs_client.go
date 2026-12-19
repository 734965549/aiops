package huawei

// ECS 原生只读采集（native-first N1 从 resource_client.go 迁出，按类型拆分是既定方向）。
// 分页审计结论（N1）：offset/limit 分页（页上限 1000），短页即拉到底；
// 截断探测内置——按 budget+1 拉取，超出 budget 判定 Truncated 并裁剪，见 §13.1。

import (
	"context"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	ecs "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/ecs/v2"
	ecsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/ecs/v2/model"
)

func (c *ResourceClient) listECS(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newECSClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 1000))
	offset := int32(0)
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &ecsmodel.ListServersDetailsRequest{
			Limit:  &pageLimit,
			Offset: &offset,
			// N4b：EP 服务端过滤——空值不传参不过滤（向后兼容）。
			EnterpriseProjectId: epFilterPtr(epID),
		}
		resp, err := callNativeListWithRetry(ctx, region, "ecs list servers page", func() (*ecsmodel.ListServersDetailsResponse, error) {
			return client.ListServersDetails(req)
		})
		if err != nil {
			logResourceError(ctx, "ecs", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Servers == nil || len(*resp.Servers) == 0 {
			break
		}
		for _, srv := range *resp.Servers {
			out = append(out, mapECSServer(region, srv))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(*resp.Servers)) < pageLimit {
			break
		}
		offset += pageLimit
	}
	return trimNativeTypeResult(out, budget), nil
}

func newECSClient(cred AKSKCredential, projectID, region string) (*ecs.EcsClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("ecs", region)
	if err != nil {
		return nil, err
	}
	client := ecs.NewEcsClient(
		ecs.EcsClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei ecs client failed")
	}
	return client, nil
}
