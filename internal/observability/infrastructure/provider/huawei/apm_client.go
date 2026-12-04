package huawei

import (
	"context"
	"strings"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	apm "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/apm/v1"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/services/apm/v1/model"
)

const defaultAPMTimeout = 30 * time.Second

// APMTimeLayout 是 APM span 搜索 start_time_string/end_time_string 的官方文档格式
// （"2022-10-25 10:03:16"）；时区未文档化，按 UTC 转换并如实登记。
const APMTimeLayout = "2006-01-02 15:04:05"

// SpanSearchClient APM span 查询客户端；生产实现为 *APMClient，单测可注入 mock。
type SpanSearchClient interface {
	SearchSpans(ctx context.Context, cred AKSKCredential, projectID, region string, query APMSpanQuery) ([]APMSpanRow, error)
}

// EnvTopologyClient APM 环境拓扑查询客户端。
type EnvTopologyClient interface {
	QueryEnvTopology(ctx context.Context, cred AKSKCredential, projectID, region string, query APMTopologyQuery) (*APMTopologyResult, error)
}

// APMSpanQuery 是平台 TraceQuery 到 APM 的最小映射入参。
type APMSpanQuery struct {
	BusinessID   int64
	EnvID        int64 // 可选；>0 时限定环境
	TraceID      string
	MinLatencyMS int
	From         int64 // epoch 秒
	To           int64
	Limit        int32
}

// APMSpanRow 是 APM span 的归一化结果。
type APMSpanRow struct {
	TraceID      string
	SpanID       string
	Operation    string
	StartTimeMS  int64
	TimeUsedMS   int64
	HasError     bool
	ErrorReasons string
	Type         string
}

// APMTopologyQuery 是环境拓扑查询入参。
type APMTopologyQuery struct {
	BusinessID int64
	EnvID      int64
	From       int64
	To         int64
}

// APMTopologyResult 是环境拓扑原始节点/边。
type APMTopologyResult struct {
	Nodes []APMTopoNode
	Lines []APMTopoLine
}

type APMTopoNode struct {
	NodeID   string
	NodeName string
	NodeType string
}

type APMTopoLine struct {
	FromNode string
	ToNode   string
}

// APMClient 封装华为云 APM span-search 与 env-topology API 调用。
type APMClient struct{}

var _ SpanSearchClient = (*APMClient)(nil)
var _ EnvTopologyClient = (*APMClient)(nil)

func NewAPMClient() *APMClient {
	return &APMClient{}
}

// SearchSpans 查询 span 数据；时间窗按官方格式串转换，单页查询不分页（契约登记）。
func (c *APMClient) SearchSpans(ctx context.Context, cred AKSKCredential, projectID, region string, query APMSpanQuery) ([]APMSpanRow, error) {
	if c == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei apm client is not configured")
	}
	if query.BusinessID <= 0 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "apm business_id is required")
	}
	client, err := newAPMClient(cred, projectID, region)
	if err != nil {
		return nil, err
	}
	pageSize := query.Limit
	if pageSize <= 0 {
		pageSize = 50
	}
	page := int32(1)
	startTime := time.Unix(query.From, 0).UTC().Format(APMTimeLayout)
	endTime := time.Unix(query.To, 0).UTC().Format(APMTimeLayout)
	body := &model.TraceSearchParam{
		Region:          region,
		BizId:           query.BusinessID,
		StartTimeString: &startTime,
		EndTimeString:   &endTime,
		PageSize:        &pageSize,
		Page:            &page,
	}
	if traceID := strings.TrimSpace(query.TraceID); traceID != "" {
		body.TraceId = &traceID
	}
	if query.MinLatencyMS > 0 {
		minLatency := int64(query.MinLatencyMS)
		body.TimeUsedMin = &minLatency
	}
	if query.EnvID > 0 {
		body.EnvId = &query.EnvID
	}
	response, err := callWithContext(ctx, func() (*model.ShowSpanSearchResponse, error) {
		return client.ShowSpanSearch(&model.ShowSpanSearchRequest{
			XBusinessId: query.BusinessID,
			Body:        body,
		})
	})
	if err != nil {
		return nil, mapCESError(err)
	}
	rows := []APMSpanRow{}
	if response.SpanInfoList != nil {
		for _, item := range *response.SpanInfoList {
			row := APMSpanRow{
				TraceID:      stringValue(item.TraceId),
				SpanID:       stringValue(item.SpanId),
				StartTimeMS:  int64Value(item.StartTime),
				TimeUsedMS:   int64Value(item.TimeUsed),
				ErrorReasons: stringValue(item.ErrorReasons),
				Type:         stringValue(item.Type),
			}
			if item.HasError != nil {
				row.HasError = *item.HasError
			}
			// operation 最佳可用字段：real_source（根 url）-> source -> class_name。
			row.Operation = firstNonEmpty(stringValue(item.RealSource), stringValue(item.Source), stringValue(item.ClassName))
			rows = append(rows, row)
		}
	}
	return rows, nil
}

// QueryEnvTopology 查询环境拓扑；时间格式与 span 搜索一致（未实测校准）。
func (c *APMClient) QueryEnvTopology(ctx context.Context, cred AKSKCredential, projectID, region string, query APMTopologyQuery) (*APMTopologyResult, error) {
	if c == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei apm client is not configured")
	}
	if query.BusinessID <= 0 || query.EnvID <= 0 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "apm business_id and env_id are required")
	}
	client, err := newAPMClient(cred, projectID, region)
	if err != nil {
		return nil, err
	}
	body := &model.EnvTopoRequest{
		TargetEnvId: query.EnvID,
		StartTime:   time.Unix(query.From, 0).UTC().Format(APMTimeLayout),
		EndTime:     time.Unix(query.To, 0).UTC().Format(APMTimeLayout),
	}
	response, err := callWithContext(ctx, func() (*model.SearchEnvTopologyResponse, error) {
		return client.SearchEnvTopology(&model.SearchEnvTopologyRequest{
			XBusinessId: query.BusinessID,
			Body:        body,
		})
	})
	if err != nil {
		return nil, mapCESError(err)
	}
	result := &APMTopologyResult{Nodes: []APMTopoNode{}, Lines: []APMTopoLine{}}
	if response.NodeList != nil {
		for _, node := range *response.NodeList {
			result.Nodes = append(result.Nodes, APMTopoNode{
				NodeID:   stringValue(node.NodeId),
				NodeName: stringValue(node.NodeName),
				NodeType: stringValue(node.NodeType),
			})
		}
	}
	if response.LineList != nil {
		for _, line := range *response.LineList {
			result.Lines = append(result.Lines, APMTopoLine{
				FromNode: stringValue(line.FromNode),
				ToNode:   stringValue(line.ToNode),
			})
		}
	}
	return result, nil
}

func newAPMClient(cred AKSKCredential, projectID, region string) (*apm.ApmClient, error) {
	projectID = strings.TrimSpace(projectID)
	region = strings.TrimSpace(region)
	if projectID == "" || region == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "project_id and region are required")
	}
	if strings.TrimSpace(cred.AccessKey) == "" || strings.TrimSpace(cred.SecretKey) == "" {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "huawei ak/sk credential is required")
	}
	auth := basic.NewCredentialsBuilder().
		WithAk(cred.AccessKey).
		WithSk(cred.SecretKey).
		WithProjectId(projectID).
		Build()
	endpoint, err := buildEndpoint("apm", region)
	if err != nil {
		return nil, err
	}
	client := apm.NewApmClient(
		apm.ApmClientBuilder().
			WithEndpoints([]string{endpoint}).
			WithHttpConfig(config.DefaultHttpConfig().WithTimeout(defaultAPMTimeout)).
			WithCredential(auth).
			Build(),
	)
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei apm client failed")
	}
	return client, nil
}

func stringValue(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func int64Value(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
