package huawei

import (
	"context"
	"strings"

	apperr "github.com/734965549/aiops/pkg/errors"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

// RDSParametersClient 是 RDS 实例参数只读接口（证据完备性 P1-6，design §7.2）：
// 返回实例当前生效的参数配置，供诊断核对 log_disconnections/超时参数等真实值。
type RDSParametersClient interface {
	ShowInstanceConfiguration(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string) ([]rdsmodel.ConfigurationParameter, error)
}

type rdsParametersClient struct{}

func NewRDSParametersClient() RDSParametersClient {
	return &rdsParametersClient{}
}

func (c *rdsParametersClient) ShowInstanceConfiguration(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string) ([]rdsmodel.ConfigurationParameter, error) {
	client, err := newHistoryRDSClient(ctx, cred, projectID, region)
	if err != nil {
		return nil, err
	}
	resp, err := callWithContext(ctx, func() (*rdsmodel.ShowInstanceConfigurationResponse, error) {
		return client.ShowInstanceConfiguration(&rdsmodel.ShowInstanceConfigurationRequest{
			InstanceId: strings.TrimSpace(instanceID),
		})
	})
	if err != nil {
		logResourceError(ctx, "rds-instance-configuration", region, err)
		return nil, mapHuaweiAPIError(err)
	}
	if resp == nil || resp.ConfigurationParameters == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "rds instance configuration returned empty response")
	}
	return *resp.ConfigurationParameters, nil
}
