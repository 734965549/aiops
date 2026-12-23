package huawei

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	lts "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/lts/v2"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/services/lts/v2/model"
)

const defaultLTSTimeout = 30 * time.Second

// LogSearchClient LTS 日志查询客户端；生产实现为 *LTSClient，单测可注入 mock。
type LogSearchClient interface {
	SearchLogs(ctx context.Context, cred AKSKCredential, projectID, region string, query LTSLogQuery) ([]LTSLogRow, error)
}

// LTSLogQuery 是平台 LogQuery 到 LTS 的最小映射入参。
type LTSLogQuery struct {
	LogGroupID  string
	LogStreamID string
	Keyword     string
	FromMS      int64
	ToMS        int64
	Limit       int32
}

// LTSLogRow 是 LTS 单行日志的归一化结果（content/line_num/labels 原样携带）。
type LTSLogRow struct {
	Content string
	LineNum string
	Labels  map[string]string
}

// LTSClient 封装华为云 LTS 日志查询与 IAM 日志组/流发现 API 调用。
type LTSClient struct {
	cacheMu sync.Mutex
	cache   map[string]ltsStreamCacheEntry
	now     func() time.Time
}

var (
	_ LogSearchClient    = (*LTSClient)(nil)
	_ LTSDiscoveryClient = (*LTSClient)(nil)
)

func NewLTSClient() *LTSClient {
	return &LTSClient{}
}

// SearchLogs 查询日志流内容；时间窗闭区间毫秒，倒序取最新。
func (c *LTSClient) SearchLogs(ctx context.Context, cred AKSKCredential, projectID, region string, query LTSLogQuery) ([]LTSLogRow, error) {
	if c == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei lts client is not configured")
	}
	if strings.TrimSpace(query.LogGroupID) == "" || strings.TrimSpace(query.LogStreamID) == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "lts log_group_id and log_stream_id are required")
	}
	if strings.TrimSpace(cred.AccessKey) == "" || strings.TrimSpace(cred.SecretKey) == "" {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "huawei ak/sk credential is required")
	}
	client, err := newLTSClient(cred, projectID, region)
	if err != nil {
		return nil, err
	}
	limit := query.Limit
	if limit <= 0 {
		limit = 100
	}
	isDesc := true
	highlight := false
	body := &model.QueryLtsLogParams{
		StartTime: strconv.FormatInt(query.FromMS, 10),
		EndTime:   strconv.FormatInt(query.ToMS, 10),
		Limit:     &limit,
		IsDesc:    &isDesc,
		Highlight: &highlight,
	}
	if keyword := strings.TrimSpace(query.Keyword); keyword != "" {
		body.Keywords = &keyword
	}
	response, err := callWithContext(ctx, func() (*model.ListLogsResponse, error) {
		return client.ListLogs(&model.ListLogsRequest{
			LogGroupId:  query.LogGroupID,
			LogStreamId: query.LogStreamID,
			Body:        body,
		})
	})
	if err != nil {
		return nil, mapCESError(err)
	}
	rows := []LTSLogRow{}
	if response.Logs != nil {
		for _, item := range *response.Logs {
			row := LTSLogRow{Labels: item.Labels}
			if item.Content != nil {
				row.Content = *item.Content
			}
			if item.LineNum != nil {
				row.LineNum = *item.LineNum
			}
			rows = append(rows, row)
		}
	}
	return rows, nil
}

func newLTSClient(cred AKSKCredential, projectID, region string) (*lts.LtsClient, error) {
	projectID = strings.TrimSpace(projectID)
	region = strings.TrimSpace(region)
	if projectID == "" || region == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "project_id and region are required")
	}
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := buildEndpoint("lts", region)
	if err != nil {
		return nil, err
	}
	client := lts.NewLtsClient(
		lts.LtsClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultLTSTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei lts client failed")
	}
	return client, nil
}
