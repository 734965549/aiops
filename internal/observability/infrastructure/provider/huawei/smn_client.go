package huawei

// SMN 消息通知主题原生只读采集。ProviderRef=topic_id（缺失时退化为 topic_urn）。
// EP 过滤使用服务端 enterprise_project_id 参数。

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	smn "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/smn/v2"
	smnmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/smn/v2/model"
)

func newSMNClient(cred AKSKCredential, projectID, region string) (*smn.SmnClient, error) {
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := resourceEndpointBuilder("smn", region)
	if err != nil {
		return nil, err
	}
	client := smn.NewSmnClient(
		smn.SmnClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultResourceTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei smn client failed")
	}
	return client, nil
}

// listSMN 列举 SMN topic。分页审计：offset/limit（页上限 100），短页即拉到底；
// 截断探测内置，见 §13.1。真机实测 topic_count=111 时单页只返回 100，必须分页。
func (c *ResourceClient) listSMN(ctx context.Context, cred AKSKCredential, projectID, region string, budget int, epID string) (NativeTypeResult, error) {
	client, err := newSMNClient(cred, projectID, region)
	if err != nil {
		return NativeTypeResult{}, err
	}
	pageLimit := int32(min(budget+1, 100))
	offset := int32(0)
	out := make([]domain.CloudResource, 0, budget+1)
	for len(out) <= budget {
		req := &smnmodel.ListTopicsRequest{
			Offset:              &offset,
			Limit:               &pageLimit,
			EnterpriseProjectId: epFilterPtr(epID),
		}
		resp, err := callNativeListWithRetry(ctx, region, "smn list topics page", func() (*smnmodel.ListTopicsResponse, error) {
			return client.ListTopics(req)
		})
		if err != nil {
			logResourceError(ctx, "smn", region, err)
			return NativeTypeResult{}, mapHuaweiAPIError(err)
		}
		if resp == nil || resp.Topics == nil || len(*resp.Topics) == 0 {
			break
		}
		topics := *resp.Topics
		for _, topic := range topics {
			out = append(out, mapSMNTopic(region, topic))
			if len(out) > budget {
				break
			}
		}
		if len(out) > budget || int32(len(topics)) < pageLimit {
			break
		}
		offset += int32(len(topics))
	}
	return trimNativeTypeResult(out, budget), nil
}

func mapSMNTopic(region string, topic smnmodel.ListTopicsItem) domain.CloudResource {
	topicURN := strings.TrimSpace(topic.TopicUrn)
	id := firstNonEmpty(strings.TrimSpace(topic.TopicId), topicURN)
	name := firstNonEmpty(strings.TrimSpace(topic.Name), id)
	labels := map[string]string{}
	if topicURN != "" {
		labels["topic_urn"] = topicURN
	}
	if v := strings.TrimSpace(topic.DisplayName); v != "" {
		labels["display_name"] = v
	}
	if v := strings.TrimSpace(topic.EnterpriseProjectId); v != "" {
		labels["enterprise_project_id"] = v
	}
	if v := strings.TrimSpace(topic.CreateTime); v != "" {
		labels["created_at"] = v
	}
	if v := strings.TrimSpace(topic.UpdateTime); v != "" {
		labels["updated_at"] = v
	}
	return domain.CloudResource{
		ResourceID:  "smn-" + id,
		Name:        name,
		Type:        "smn",
		Region:      region,
		Status:      "",
		ProviderRef: id,
		Labels:      labels,
	}
}
