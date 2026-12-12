package observability

import (
	"context"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	huawei "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// postgresInstancePrivateIPResolver 是 RDS 客户端的可选私网 IP 查询能力
// （与 InstanceTimezone 同一可选语义：老测试桩可以不实现）。
type postgresInstancePrivateIPResolver interface {
	InstancePrivateIPs(ctx context.Context, cred huawei.AKSKCredential, projectID, region, instanceID string) ([]string, error)
}

// TraceInstanceCoordinateResolverAdapter 用采集链已有的 integration 账号与凭据解析链路，
// 在内存阶段读取 RDS 实例私网 IP（证据完备性 P1-4b）。返回坐标只用于 server.address
// 内存命中：调用方绝不持久化、不落日志、不下推为查询过滤。
type TraceInstanceCoordinateResolverAdapter struct {
	accounts    AccountResolver
	credentials AKSKResolver
	history     huawei.RDSHistoryClient
}

func NewTraceInstanceCoordinateResolver(accounts AccountResolver, credentials AKSKResolver, history huawei.RDSHistoryClient) *TraceInstanceCoordinateResolverAdapter {
	return &TraceInstanceCoordinateResolverAdapter{accounts: accounts, credentials: credentials, history: history}
}

var _ aiapp.TraceInstanceCoordinateResolver = (*TraceInstanceCoordinateResolverAdapter)(nil)

func (r *TraceInstanceCoordinateResolverAdapter) ResolveInstancePrivateIPs(ctx context.Context, q aiapp.TraceEvidenceCollectQuery) ([]string, error) {
	if r == nil || r.accounts == nil || r.credentials == nil || r.history == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "trace instance coordinate resolver is not configured")
	}
	resolver, ok := r.history.(postgresInstancePrivateIPResolver)
	if !ok || resolver == nil {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "rds client does not support instance private ip lookup")
	}
	snapshot, err := r.accounts.ResolveAccount(ctx, strings.TrimSpace(q.AccountID))
	if err != nil {
		return nil, err
	}
	if snapshot == nil {
		return nil, apperr.New(apperr.CodeNotFound, "integration account not found")
	}
	if snapshot.AuthType != "ak_sk" {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "instance coordinate lookup requires ak_sk auth")
	}
	projectID := strings.TrimSpace(obsapp.ParseSyncModeConfig(snapshot.ExtraConfig).ResolveProjectID(q.Region, strings.TrimSpace(snapshot.ProjectID)))
	if projectID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "project_id is required for instance coordinate lookup")
	}
	cred, err := r.credentials.ResolveAKSK(ctx, *snapshot)
	if err != nil {
		return nil, err
	}
	return resolver.InstancePrivateIPs(ctx, cred, projectID, strings.TrimSpace(q.Region), strings.TrimSpace(q.InstanceID))
}
