package huawei

// RDS 实例原生只读采集（native-first N1 从 resource_client.go 迁出）。
// 分页审计结论（N1）：offset/limit 分页（页上限 100），短页即拉到底；
// 截断探测内置——按 budget+1 拉取，超出 budget 判定 Truncated 并裁剪，见 §13.1。

import (
	"context"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	rds "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

func (c *ResourceClient) listRDS(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newRDSClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 100))
	offset := int32(0)
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &rdsmodel.ListInstancesRequest{
			Limit:  &pageLimit,
			Offset: &offset,
		}
		resp, err := callNativeListWithRetry(ctx, region, "rds list instances page", func() (*rdsmodel.ListInstancesResponse, error) {
			return client.ListInstances(req)
		})
		if err != nil {
			logResourceError(ctx, "rds", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Instances == nil || len(*resp.Instances) == 0 {
			break
		}
		for _, inst := range *resp.Instances {
			// N4b：SDK 请求无 EP 参数，客户端过滤——预算按命中行计额，翻页按原始页推进。
			if !epClientSideMatch(inst.EnterpriseProjectId, epID) {
				continue
			}
			out = append(out, mapRDSInstance(region, inst))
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

func newRDSClient(cred AKSKCredential, projectID, region string) (*rds.RdsClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("rds", region)
	if err != nil {
		return nil, err
	}
	client := rds.NewRdsClient(
		rds.RdsClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei rds client failed")
	}
	return client, nil
}
