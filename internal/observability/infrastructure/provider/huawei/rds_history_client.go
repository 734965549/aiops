package huawei

import (
	"context"
	"strings"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/auth/basic"
	"github.com/huaweicloud/huaweicloud-sdk-go-v3/core/config"
	rds "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

// RDSHistoryClient 是 RDS for PostgreSQL 历史会话分析只读接口。
type RDSHistoryClient interface {
	ListSessions(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string, startMS, endMS int64, offset, limit int32) ([]rdsmodel.Session, int32, error)
	ListWaitEvents(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string, startMS, endMS int64, offset, limit int32) ([]rdsmodel.Event, int32, error)
	ListTopSQL(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string, startMS, endMS int64, offset, limit int32) ([]rdsmodel.TopSql, int32, error)
}

type rdsHistoryClient struct{}

func NewRDSHistoryClient() RDSHistoryClient {
	return &rdsHistoryClient{}
}

// InstanceTimezone 尽力读取实例配置的 time_zone。它不是 RDSHistoryClient 的必选能力：
// 旧测试桩或未授权 rds:instance:list 的账号可以缺失/失败，采集器必须显式降级。
func (c *rdsHistoryClient) InstanceTimezone(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string) (string, error) {
	instance, err := queryRDSInstance(ctx, cred, projectID, region, instanceID)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(instance.TimeZone), nil
}

// InstancePrivateIPs 尽力读取实例私网 IP 列表（证据完备性 P1-4b trace 证据的目标实例内存匹配）。
// 与 InstanceTimezone 同一可选能力语义：调用方只在内存生命周期使用返回值做命中判定，
// 绝不持久化/落日志；未授权或失败时调用方显式降级。
func (c *rdsHistoryClient) InstancePrivateIPs(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string) ([]string, error) {
	instance, err := queryRDSInstance(ctx, cred, projectID, region, instanceID)
	if err != nil {
		return nil, err
	}
	ips := make([]string, 0, len(instance.PrivateIps))
	for _, ip := range instance.PrivateIps {
		if trimmed := strings.TrimSpace(ip); trimmed != "" {
			ips = append(ips, trimmed)
		}
	}
	return ips, nil
}

// queryRDSInstance 按实例 ID 查询 RDS 实例详情（ListInstances 单页一条）。
func queryRDSInstance(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string) (*rdsmodel.InstanceResponse, error) {
	client, err := newHistoryRDSClient(ctx, cred, projectID, region)
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(instanceID)
	limit := int32(1)
	resp, err := callWithContext(ctx, func() (*rdsmodel.ListInstancesResponse, error) {
		return client.ListInstances(&rdsmodel.ListInstancesRequest{Id: &id, Limit: &limit})
	})
	if err != nil {
		return nil, mapHuaweiAPIError(err)
	}
	if resp == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "rds instance query returned empty response")
	}
	if resp.Instances == nil || len(*resp.Instances) == 0 {
		return nil, apperr.New(apperr.CodeNotFound, "rds instance not found")
	}
	return &(*resp.Instances)[0], nil
}

func (c *rdsHistoryClient) ListSessions(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string, startMS, endMS int64, offset, limit int32) ([]rdsmodel.Session, int32, error) {
	client, err := newHistoryRDSClient(ctx, cred, projectID, region)
	if err != nil {
		return nil, 0, err
	}
	resp, err := callWithContext(ctx, func() (*rdsmodel.ListHistorySessionsResponse, error) {
		return client.ListHistorySessions(&rdsmodel.ListHistorySessionsRequest{
			InstanceId: strings.TrimSpace(instanceID), StartTime: startMS, EndTime: endMS,
			Offset: &offset, Limit: &limit,
		})
	})
	if err != nil {
		logResourceError(ctx, "rds-history-sessions", region, err)
		return nil, 0, mapHuaweiAPIError(err)
	}
	if resp == nil {
		return nil, 0, apperr.New(apperr.CodeUnavailable, "rds history sessions returned empty response")
	}
	total := historyTotalCount(resp.TotalCount)
	if resp.Sessions == nil {
		return nil, total, nil
	}
	return *resp.Sessions, total, nil
}

func (c *rdsHistoryClient) ListWaitEvents(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string, startMS, endMS int64, offset, limit int32) ([]rdsmodel.Event, int32, error) {
	client, err := newHistoryRDSClient(ctx, cred, projectID, region)
	if err != nil {
		return nil, 0, err
	}
	resp, err := callWithContext(ctx, func() (*rdsmodel.ListHistoryWaitEventsResponse, error) {
		return client.ListHistoryWaitEvents(&rdsmodel.ListHistoryWaitEventsRequest{
			InstanceId: strings.TrimSpace(instanceID), StartTime: startMS, EndTime: endMS,
			Offset: &offset, Limit: &limit,
		})
	})
	if err != nil {
		logResourceError(ctx, "rds-history-wait-events", region, err)
		return nil, 0, mapHuaweiAPIError(err)
	}
	if resp == nil {
		return nil, 0, apperr.New(apperr.CodeUnavailable, "rds history wait events returned empty response")
	}
	total := historyTotalCount(resp.TotalCount)
	if resp.Events == nil {
		return nil, total, nil
	}
	return *resp.Events, total, nil
}

func (c *rdsHistoryClient) ListTopSQL(ctx context.Context, cred AKSKCredential, projectID, region, instanceID string, startMS, endMS int64, offset, limit int32) ([]rdsmodel.TopSql, int32, error) {
	client, err := newHistoryRDSClient(ctx, cred, projectID, region)
	if err != nil {
		return nil, 0, err
	}
	resp, err := callWithContext(ctx, func() (*rdsmodel.ListHistoryTopSqlsResponse, error) {
		return client.ListHistoryTopSqls(&rdsmodel.ListHistoryTopSqlsRequest{
			InstanceId: strings.TrimSpace(instanceID), StartTime: startMS, EndTime: endMS,
			Offset: &offset, Limit: &limit,
		})
	})
	if err != nil {
		logResourceError(ctx, "rds-history-top-sql", region, err)
		return nil, 0, mapHuaweiAPIError(err)
	}
	if resp == nil {
		return nil, 0, apperr.New(apperr.CodeUnavailable, "rds history top sql returned empty response")
	}
	total := historyTotalCount(resp.TotalCount)
	if resp.TopSqls == nil {
		return nil, total, nil
	}
	return *resp.TopSqls, total, nil
}

func historyTotalCount(total *int32) int32 {
	if total == nil {
		return -1
	}
	return *total
}

func newHistoryRDSClient(ctx context.Context, cred AKSKCredential, projectID, region string) (*rds.RdsClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	timeout := defaultResourceTimeout
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, context.DeadlineExceeded
		}
		if remaining < timeout {
			timeout = remaining
		}
	}
	auth := basic.NewCredentialsBuilder().WithAk(cred.AccessKey).WithSk(cred.SecretKey).WithProjectId(projectID).Build()
	endpoint, err := buildEndpoint("rds", region)
	if err != nil {
		return nil, err
	}
	client := rds.NewRdsClient(rds.RdsClientBuilder().
		WithEndpoints([]string{endpoint}).
		WithHttpConfig(config.DefaultHttpConfig().WithTimeout(timeout)).
		WithCredential(auth).
		Build())
	if client == nil {
		return nil, apperr.New(apperr.CodeInternal, "create huawei rds history client failed")
	}
	return client, nil
}
