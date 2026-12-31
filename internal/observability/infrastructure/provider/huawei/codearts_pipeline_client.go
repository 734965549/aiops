package huawei

import (
	"context"
	"strings"
	"time"

	capipe "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/codeartspipeline/v2"
	capipem "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/codeartspipeline/v2/model"

	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
)

// CodeArtsPipelineRun 是 CodeArts 流水线运行记录的只读摘要（步骤 12.3）。
// 不携带提交说明、代码仓地址与构建参数——只保留补全操作人/提交号/详情链接所需字段。
type CodeArtsPipelineRun struct {
	PipelineID   string
	PipelineName string
	RunID        string
	Status       string
	OperatorName string
	CommitID     string
	ChangeURL    string
	StartTime    *time.Time
	EndTime      *time.Time
	ImageTags    []string
}

// CodeArtsPipelineClient 是 CodeArts Pipeline 只读查询客户端（ListPipelines + ListPipelineRuns）。
type CodeArtsPipelineClient interface {
	ListPipelineRuns(ctx context.Context, cred AKSKCredential, projectID, region, groupPathID string, from, to time.Time, serviceNames []string) ([]CodeArtsPipelineRun, error)
}

type codeArtsPipelineClient struct{}

func NewCodeArtsPipelineClient() CodeArtsPipelineClient { return &codeArtsPipelineClient{} }

// ListPipelineRuns 按服务名（流水线名称模糊过滤）收集窗口内的流水线运行记录。
// 只读；失败返回映射后的错误（不输出凭据/令牌）。
func (c *codeArtsPipelineClient) ListPipelineRuns(ctx context.Context, cred AKSKCredential, projectID, region, groupPathID string, from, to time.Time, serviceNames []string) ([]CodeArtsPipelineRun, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	projectID = strings.TrimSpace(projectID)
	region = strings.TrimSpace(region)
	if projectID == "" || region == "" {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "codearts project_id and region are required")
	}
	endpoint, err := resourceEndpointBuilder("codearts", region)
	if err != nil {
		return nil, err
	}
	client := capipe.NewCodeArtsPipelineClient(capipe.CodeArtsPipelineClientBuilder().
		WithEndpoints([]string{endpoint}).
		WithHttpConfig(config.DefaultHttpConfig().WithTimeout(20 * time.Second)).
		WithCredential(basic.NewCredentialsBuilder().WithAk(cred.AccessKey).WithSk(cred.SecretKey).WithProjectId(projectID).Build()).
		Build())
	pipelines := map[string]string{}
	names := serviceNames
	if len(names) == 0 {
		names = []string{""}
	}
	for _, name := range names {
		offset := int64(0)
		limit := int64(100)
		for {
			query := &capipem.ListPipelineQuery{ProjectId: &projectID, Offset: &offset, Limit: &limit}
			if name != "" {
				n := name
				query.Name = &n
			}
			if groupPathID != "" {
				g := groupPathID
				byGroup := true
				query.GroupPathId = &g
				query.ByGroup = &byGroup
			}
			resp, listErr := client.ListPipelines(&capipem.ListPipelinesRequest{ProjectId: projectID, Body: query})
			if listErr != nil {
				return nil, mapHuaweiAPIError(listErr)
			}
			if resp == nil || resp.Pipelines == nil || len(*resp.Pipelines) == 0 {
				break
			}
			for _, p := range *resp.Pipelines {
				id := ptrString(p.PipelineId)
				if id != "" {
					pipelines[id] = ptrString(p.Name)
				}
			}
			if len(*resp.Pipelines) < int(limit) {
				break
			}
			offset += limit
			if offset > 1000 {
				break
			}
		}
	}
	if len(pipelines) == 0 {
		return []CodeArtsPipelineRun{}, nil
	}
	cst := time.FixedZone("CST", 8*3600)
	startStr := from.In(cst).Format("2006-01-02 15:04:05")
	endStr := to.In(cst).Format("2006-01-02 15:04:05")
	sortKey, sortDir := "start_time", "desc"
	out := []CodeArtsPipelineRun{}
	for pipelineID, pipelineName := range pipelines {
		offset := int64(0)
		limit := int64(50)
		for {
			query := &capipem.ListPipelineRunsQuery{
				Offset: &offset, Limit: &limit, StartTime: &startStr, EndTime: &endStr,
				SortKey: &sortKey, SortDir: &sortDir,
			}
			resp, runsErr := client.ListPipelineRuns(&capipem.ListPipelineRunsRequest{
				ProjectId: projectID, PipelineId: pipelineID, Body: query,
			})
			if runsErr != nil {
				return nil, mapHuaweiAPIError(runsErr)
			}
			if resp == nil || resp.PipelineRuns == nil || len(*resp.PipelineRuns) == 0 {
				break
			}
			for _, run := range *resp.PipelineRuns {
				item := CodeArtsPipelineRun{
					PipelineID: pipelineID, PipelineName: pipelineName,
					RunID: ptrString(run.PipelineRunId), Status: ptrString(run.Status),
					OperatorName: ptrString(run.ExecutorName), ChangeURL: ptrString(run.DetailUrl),
					StartTime: unixToTimePtr(run.StartTime), EndTime: unixToTimePtr(run.EndTime),
				}
				if run.BuildParams != nil {
					item.CommitID = ptrString(run.BuildParams.CommitId)
				}
				out = append(out, item)
			}
			if len(*resp.PipelineRuns) < int(limit) {
				break
			}
			offset += limit
			if offset > 500 {
				break
			}
		}
	}
	return out, nil
}

// unixToTimePtr 宽容解析接口返回的毫秒/秒 epoch 时间戳。
func unixToTimePtr(value *int64) *time.Time {
	if value == nil || *value <= 0 {
		return nil
	}
	raw := *value
	sec := raw
	if raw > 1e12 {
		sec = raw / 1000
	}
	t := time.Unix(sec, 0).UTC()
	return &t
}
