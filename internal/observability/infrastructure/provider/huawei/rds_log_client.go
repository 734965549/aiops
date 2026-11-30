package huawei

import (
	"context"
	"strings"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

// RDSLogClient 是 RDS for PostgreSQL 慢日志与错误日志只读查询接口。
// 需要 IAM 授权项 rds:log:getSlowLogs / rds:log:getErrorLogs；
// 窗口最长覆盖当前时间前一个月，与历史会话 7 天窗口取交集后仍满足诊断需求。
type RDSLogClient interface {
	ListSlowLogs(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string, startMS, endMS int64, offset, limit int64) ([]rdsmodel.SlowLog, int32, error)
	ListErrorLogs(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string, startMS, endMS int64, offset, limit int64) ([]rdsmodel.ErrorLog, int32, error)
}

type rdsLogClient struct{}

func NewRDSLogClient() RDSLogClient {
	return &rdsLogClient{}
}

func (c *rdsLogClient) ListSlowLogs(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string, startMS, endMS int64, offset, limit int64) ([]rdsmodel.SlowLog, int32, error) {
	client, err := newHistoryRDSClient(ctx, cred, projectID, region)
	if err != nil {
		return nil, 0, err
	}
	resp, err := callWithContext(ctx, func() (*rdsmodel.ListSlowLogsNewResponse, error) {
		return client.ListSlowLogsNew(&rdsmodel.ListSlowLogsNewRequest{
			InstanceId: strings.TrimSpace(instanceID),
			StartDate:  rdsLogTimeFormat(startMS), EndDate: rdsLogTimeFormat(endMS),
			Offset: &offset, Limit: &limit,
		})
	})
	if err != nil {
		logResourceError(ctx, "rds-slow-log", region, err)
		return nil, 0, mapHuaweiAPIError(err)
	}
	if resp == nil {
		return nil, 0, apperr.New(apperr.CodeUnavailable, "rds slow log returned empty response")
	}
	total := historyTotalCount(resp.TotalRecord)
	if resp.SlowLogList == nil {
		return nil, total, nil
	}
	return *resp.SlowLogList, total, nil
}

func (c *rdsLogClient) ListErrorLogs(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string, startMS, endMS int64, offset, limit int64) ([]rdsmodel.ErrorLog, int32, error) {
	client, err := newHistoryRDSClient(ctx, cred, projectID, region)
	if err != nil {
		return nil, 0, err
	}
	resp, err := callWithContext(ctx, func() (*rdsmodel.ListErrorLogsNewResponse, error) {
		return client.ListErrorLogsNew(&rdsmodel.ListErrorLogsNewRequest{
			InstanceId: strings.TrimSpace(instanceID),
			StartDate:  rdsLogTimeFormat(startMS), EndDate: rdsLogTimeFormat(endMS),
			Offset: &offset, Limit: &limit,
		})
	})
	if err != nil {
		logResourceError(ctx, "rds-error-log", region, err)
		return nil, 0, mapHuaweiAPIError(err)
	}
	if resp == nil {
		return nil, 0, apperr.New(apperr.CodeUnavailable, "rds error log returned empty response")
	}
	total := historyTotalCount(resp.TotalRecord)
	if resp.ErrorLogList == nil {
		return nil, total, nil
	}
	return *resp.ErrorLogList, total, nil
}

// rdsLogTimeFormat 输出 RDS 日志接口要求的 "yyyy-mm-ddThh:mm:ssZ" 形式。
// 统一使用 UTC 偏移 +0000，避免服务端本地时区差异导致窗口漂移。
func rdsLogTimeFormat(ms int64) string {
	return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05-0700")
}
