package huawei

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/sdkerr"
	swr "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/swr/v2"
	swrmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/swr/v2/model"
)

// SWR 镜像 tag 元数据只读客户端（优先级 3）。
// 通过账号 AK/SK 调用 SWR ListRepositoryTags，只读取 tag/digest/size/created/updated；
// 不下载镜像、不读取镜像内容、不做任何写操作。

const defaultSWRTimeout = 20 * time.Second

// SWRTag 是 SWR tag 元数据的最小视图。
type SWRTag struct {
	Tag       string
	Digest    string
	SizeBytes int64
	CreatedAt *time.Time
	UpdatedAt *time.Time
	Path      string
}

// SWRClient 是 SWR 只读查询接口（生产实现为 *swrClient，单测可注入 fake）。
type SWRClient interface {
	ListRepositoryTags(ctx context.Context, cred AKSKCredential, projectID, region, namespace, repository, tag string) ([]SWRTag, error)
}

type swrClient struct {
	endpointOverride string // 仅单测注入 httptest 地址；生产恒为空。
}

func NewSWRClient() SWRClient { return &swrClient{} }

// ListRepositoryTags 查询指定仓库的 tag 列表；tag 非空时尽量在服务端过滤并在本地精确匹配。
func (c *swrClient) ListRepositoryTags(ctx context.Context, cred AKSKCredential, projectID, region, namespace, repository, tag string) ([]SWRTag, error) {
	if c == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei swr client is not configured")
	}
	namespace, repository, region = strings.TrimSpace(namespace), strings.TrimSpace(repository), strings.TrimSpace(region)
	if namespace == "" || repository == "" || region == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "swr namespace, repository and region are required")
	}
	endpoint := c.endpointOverride
	if endpoint == "" {
		var err error
		endpoint, err = buildEndpoint("swr", region)
		if err != nil {
			return nil, err
		}
	}
	auth := basic.NewCredentialsBuilder().WithAk(cred.AccessKey).WithSk(cred.SecretKey).WithProjectId(strings.TrimSpace(projectID)).Build()
	client := swr.NewSwrClient(swr.SwrClientBuilder().
		WithEndpoints([]string{endpoint}).
		WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultSWRTimeout)).
		WithCredential(auth).Build())
	limit := "100"
	req := &swrmodel.ListRepositoryTagsRequest{
		ContentType: swrmodel.GetListRepositoryTagsRequestContentTypeEnum().APPLICATION_JSON,
		Namespace:   namespace, Repository: repository, Limit: &limit,
	}
	if tag = strings.TrimSpace(tag); tag != "" {
		req.Tag = &tag
	}
	resp, err := callWithContext(ctx, func() (*swrmodel.ListRepositoryTagsResponse, error) {
		return client.ListRepositoryTags(req)
	})
	if err != nil {
		return nil, swrErrorDetail(err)
	}
	if resp == nil || resp.Body == nil {
		return []SWRTag{}, nil
	}
	out := make([]SWRTag, 0, len(*resp.Body))
	for _, item := range *resp.Body {
		if tag != "" && strings.TrimSpace(item.Tag) != tag {
			continue
		}
		out = append(out, SWRTag{
			Tag: item.Tag, Digest: item.Digest, SizeBytes: item.Size,
			CreatedAt: parseSWRTime(item.Created), UpdatedAt: parseSWRTime(item.Updated), Path: item.Path,
		})
	}
	return out, nil
}

// swrErrorDetail 保留 HTTP 状态与错误码用于排障（不输出请求签名/凭据）；其余错误走统一映射。
func swrErrorDetail(err error) error {
	var svcErr *sdkerr.ServiceResponseError
	if errors.As(err, &svcErr) && svcErr != nil {
		return apperr.New(apperr.CodeUnavailable, fmt.Sprintf("swr list repository tags failed: http=%d code=%s", svcErr.StatusCode, strings.TrimSpace(svcErr.ErrorCode)))
	}
	return mapHuaweiAPIError(err)
}

func parseSWRTime(value string) *time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	layouts := []string{time.RFC3339, "2006-01-02T15:04:05Z", "2006-01-02T15:04:05.000Z", "2006-01-02 15:04:05"}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, value); err == nil {
			utc := parsed.UTC()
			return &utc
		}
	}
	return nil
}
