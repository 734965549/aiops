package huawei

// DMS 实例原生只读采集（native-first N1 从 resource_client.go 迁出）。
// 华为云 SDK 把 DMS 拆为 kafka 与 rocketmq 两个服务包，cloud_resource_type 统一为 dms。
// 分页审计结论（N1）：两子服务均为 offset/limit 分页（页上限 50），短页即拉到底。
//
// 完整性语义（N1 重写，见 ADR 决策 2）：
//   - Kafka 与 RocketMQ 是独立子服务，各自按 budget+1 独立探测截断；
//   - 任一子服务失败不阻断另一个，失败子服务记 warning（dms.kafka/dms.rocketmq）且
//     结果标 Partial——已返回资源有效可入库，但枚举不完整，不得参与 stale；
//   - 两子服务都失败才返回错误；合并后超出 budget 同样判定 Truncated。

import (
	"context"
	"strconv"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	kafka "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/kafka/v2"
	kafkamodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/kafka/v2/model"
	rocketmq "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rocketmq/v2"
	rocketmqmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rocketmq/v2/model"
)

func (c *ResourceClient) listDMS(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	// 两个子服务独立分页探测：完整性判定要求两者都被查询到底，
	// 不能因 kafka 填满 budget 而跳过 rocketmq（否则枚举完整性不可知）。
	kafkaRes, kafkaErr := c.listDMSKafka(ctx, cred, projectID, region, budget, epID)
	rocketRes, rocketErr := c.listDMSRocketMQ(ctx, cred, projectID, region, budget, epID)
	// 两个子服务都失败才返回错误；部分成功时返回已收集结果 + warnings + Partial 标记。
	if kafkaErr != nil && rocketErr != nil {
		return NativeTypeResult{}, kafkaErr
	}
	result := NativeTypeResult{}
	if kafkaErr != nil {
		result.Warnings = append(result.Warnings, "dms.kafka")
		result.Partial = true
	} else {
		result.Resources = append(result.Resources, kafkaRes.Resources...)
		result.Truncated = result.Truncated || kafkaRes.Truncated
	}
	if rocketErr != nil {
		result.Warnings = append(result.Warnings, "dms.rocketmq")
		result.Partial = true
	} else {
		result.Resources = append(result.Resources, rocketRes.Resources...)
		result.Truncated = result.Truncated || rocketRes.Truncated
	}
	// 合并后超出 budget 同样是截断：裁剪后持久化的集合不完整，禁止 stale。
	if len(result.Resources) > budget {
		result.Resources = result.Resources[:budget]
		result.Truncated = true
	}
	return result, nil
}

// listDMSKafka 列举 Kafka 实例，offset 分页。engine 必填，limit 最大 50，offset/limit 为 string。
func (c *ResourceClient) listDMSKafka(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newKafkaClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 50))
	if pageLimit <= 0 {
		pageLimit = 50
	}
	offset := int32(0)
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		limitStr := strconv.Itoa(int(pageLimit))
		offsetStr := strconv.Itoa(int(offset))
		req := &kafkamodel.ListInstancesRequest{
			Engine: kafkamodel.GetListInstancesRequestEngineEnum().KAFKA,
			Limit:  &limitStr,
			Offset: &offsetStr,
			// N4b：EP 服务端过滤。
			EnterpriseProjectId: epFilterPtr(epID),
		}
		resp, err := callNativeListWithRetry(ctx, region, "dms.kafka list instances page", func() (*kafkamodel.ListInstancesResponse, error) {
			return client.ListInstances(req)
		})
		if err != nil {
			logResourceError(ctx, "dms.kafka", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Instances == nil || len(*resp.Instances) == 0 {
			break
		}
		for _, inst := range *resp.Instances {
			out = append(out, mapDMSKafkaInstance(region, inst))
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

// listDMSRocketMQ 列举 RocketMQ 实例，offset 分页。engine 必填，limit 最大 50。
func (c *ResourceClient) listDMSRocketMQ(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newRocketMQClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 50))
	if pageLimit <= 0 {
		pageLimit = 50
	}
	offset := int32(0)
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &rocketmqmodel.ListInstancesRequest{
			Engine: rocketmqmodel.GetListInstancesRequestEngineEnum().ROCKETMQ,
			Limit:  &pageLimit,
			Offset: &offset,
			// N4b：EP 服务端过滤。
			EnterpriseProjectId: epFilterPtr(epID),
		}
		resp, err := callNativeListWithRetry(ctx, region, "dms.rocketmq list instances page", func() (*rocketmqmodel.ListInstancesResponse, error) {
			return client.ListInstances(req)
		})
		if err != nil {
			logResourceError(ctx, "dms.rocketmq", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Instances == nil || len(*resp.Instances) == 0 {
			break
		}
		for _, inst := range *resp.Instances {
			out = append(out, mapDMSRocketMQInstance(region, inst))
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

func newKafkaClient(cred AKSKCredential, projectID, region string) (*kafka.KafkaClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("dms", region)
	if err != nil {
		return nil, err
	}
	client := kafka.NewKafkaClient(
		kafka.KafkaClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei kafka client failed")
	}
	return client, nil
}

func newRocketMQClient(cred AKSKCredential, projectID, region string) (*rocketmq.RocketMQClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("dms", region)
	if err != nil {
		return nil, err
	}
	client := rocketmq.NewRocketMQClient(
		rocketmq.RocketMQClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei rocketmq client failed")
	}
	return client, nil
}
