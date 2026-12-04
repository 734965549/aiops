package huawei

import (
	"context"
	"fmt"
	"strings"

	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// searchLogsLTS 走真实 LTS 日志查询。诚实边界（契约登记）：
//   - 账号 extra_config 必须配置 lts_log_group_id/lts_log_stream_id，缺失显式失败不回退 fake；
//   - 平台 LogQuery 无 region 字段，取账号首个 region 解析 project_id/endpoint；
//   - lts_service_name 配置后，查询 service 不匹配显式报错（防静默查错流）；
//   - trace_id 无服务端索引，按返回 content 本地子串过滤；
//   - 服务端 keywords 精确搜索映射 keyword；level 无来源不臆造。
func (a *Adapter) searchLogsLTS(ctx context.Context, pctx domain.ProviderContext, q domain.LogQuery) ([]domain.LogEntry, error) {
	if a == nil || a.credentials == nil || a.lts == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei lts adapter is not configured")
	}
	ltsCfg := ParseLTSConfig(pctx.Account.ExtraConfig)
	if !ltsCfg.Configured() {
		return nil, apperr.New(apperr.CodeFailedPrecondition,
			"huawei lts logs require lts_log_group_id and lts_log_stream_id in account extra_config")
	}
	if service := strings.TrimSpace(q.Service); service != "" && ltsCfg.ServiceName != "" && service != ltsCfg.ServiceName {
		return nil, apperr.New(apperr.CodeFailedPrecondition,
			fmt.Sprintf("service %q does not match the configured lts stream service %q", service, ltsCfg.ServiceName))
	}
	cred, err := a.credentials.ResolveAKSK(ctx, pctx.Account)
	if err != nil {
		return nil, err
	}
	region := ""
	if len(pctx.Account.Regions) > 0 {
		region = strings.TrimSpace(pctx.Account.Regions[0])
	}
	cfg := obsapp.ParseSyncModeConfig(pctx.Account.ExtraConfig)
	projectID := cfg.ResolveProjectID(region, strings.TrimSpace(pctx.Account.ProjectID))
	if projectID == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "project_id is required")
	}
	rows, err := a.lts.SearchLogs(ctx, cred, projectID, region, LTSLogQuery{
		LogGroupID:  ltsCfg.LogGroupID,
		LogStreamID: ltsCfg.LogStreamID,
		Keyword:     q.Keyword,
		FromMS:      q.From * 1000,
		ToMS:        q.To * 1000,
		Limit:       int32(q.Limit),
	})
	if err != nil {
		return nil, err
	}
	service := ltsCfg.ServiceName
	if service == "" {
		service = strings.TrimSpace(q.Service)
	}
	entries := MapLTSLogRows(rows, service)
	// trace_id 本地子串过滤（LTS 无 trace 索引，契约如实登记）。
	if traceID := strings.TrimSpace(q.TraceID); traceID != "" {
		out := entries[:0]
		for _, entry := range entries {
			if strings.Contains(entry.Message, traceID) {
				out = append(out, entry)
			}
		}
		entries = out
	}
	return entries, nil
}
