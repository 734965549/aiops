package huawei

import (
	"context"
	"strings"

	obsapp "github.com/734965549/aiops/internal/observability/application"
	"github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// queryTracesAPM 走真实 APM span 查询。诚实边界（契约登记）：
//   - extra_config 必须配置 apm_business_id（数字应用 ID，APM 控制台获取），缺失显式失败；
//   - service 过滤无诚实映射（APM 用数字 app/instance ID 体系，span 无服务名），
//     传入非空 service 显式失败不静默丢弃；
//   - trace_id/min_latency_ms 服务端过滤；error_only 按 has_error 本地过滤；
//   - 时间格式按官方文档 "2006-01-02 15:04:05" UTC 转换（时区未文档化）；
//   - 单页查询不分页；span 无服务名，Service 字段留空如实登记；
//   - start_time/time_used 单位（毫秒）未实测校准。
func (a *Adapter) queryTracesAPM(ctx context.Context, pctx domain.ProviderContext, q domain.TraceQuery) ([]domain.TraceSpan, error) {
	if a == nil || a.credentials == nil || a.apmSpans == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei apm adapter is not configured")
	}
	apmCfg := ParseAPMConfig(pctx.Account.ExtraConfig)
	if !apmCfg.Configured() {
		return nil, apperr.New(apperr.CodeFailedPrecondition,
			"huawei apm traces require apm_business_id in account extra_config")
	}
	if service := strings.TrimSpace(q.Service); service != "" {
		return nil, apperr.New(apperr.CodeFailedPrecondition,
			"huawei apm span search does not support service name filtering (numeric app/instance id model); leave service empty")
	}
	cred, region, projectID, err := a.resolveAKSKRegionProject(ctx, pctx)
	if err != nil {
		return nil, err
	}
	rows, err := a.apmSpans.SearchSpans(ctx, cred, projectID, region, APMSpanQuery{
		BusinessID:   apmCfg.BusinessID,
		EnvID:        apmCfg.EnvID,
		TraceID:      q.TraceID,
		MinLatencyMS: q.MinLatencyMS,
		From:         q.From,
		To:           q.To,
		Limit:        int32(q.Limit),
	})
	if err != nil {
		return nil, err
	}
	spans := make([]domain.TraceSpan, 0, len(rows))
	for _, row := range rows {
		span := domain.TraceSpan{
			TraceID:      row.TraceID,
			SpanID:       row.SpanID,
			Operation:    row.Operation,
			StartTime:    row.StartTimeMS / 1000,
			DurationMS:   int(row.TimeUsedMS),
			Error:        row.HasError,
			ErrorSummary: row.ErrorReasons,
		}
		if row.HasError {
			span.Status = "error"
		} else {
			span.Status = "ok"
		}
		spans = append(spans, span)
	}
	// error_only 本地过滤（has_error 服务端过滤口径未实测不臆造）。
	if q.ErrorOnly {
		out := spans[:0]
		for _, span := range spans {
			if span.Error {
				out = append(out, span)
			}
		}
		spans = out
	}
	return spans, nil
}

// queryTopologyAPM 走真实 APM 环境拓扑。诚实边界（契约登记）：
//   - 必须配置 apm_business_id + apm_env_id（拓扑以环境为边界），缺失显式失败；
//   - application_id 与 APM 数字 ID 无映射，不参与过滤（返回环境全图）；
//   - env 拓扑响应无错误率/调用量统计字段，节点 error_rate/p95 与边 call_count 留零不臆造。
func (a *Adapter) queryTopologyAPM(ctx context.Context, pctx domain.ProviderContext, q domain.TopologyQuery) (*domain.TopologySnapshot, error) {
	if a == nil || a.credentials == nil || a.apmTopology == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "huawei apm adapter is not configured")
	}
	apmCfg := ParseAPMConfig(pctx.Account.ExtraConfig)
	if !apmCfg.TopologyConfigured() {
		return nil, apperr.New(apperr.CodeFailedPrecondition,
			"huawei apm topology requires apm_business_id and apm_env_id in account extra_config")
	}
	cred, region, projectID, err := a.resolveAKSKRegionProject(ctx, pctx)
	if err != nil {
		return nil, err
	}
	result, err := a.apmTopology.QueryEnvTopology(ctx, cred, projectID, region, APMTopologyQuery{
		BusinessID: apmCfg.BusinessID,
		EnvID:      apmCfg.EnvID,
		From:       q.From,
		To:         q.To,
	})
	if err != nil {
		return nil, err
	}
	snapshot := &domain.TopologySnapshot{Nodes: []domain.TopologyNode{}, Edges: []domain.TopologyEdge{}}
	for _, node := range result.Nodes {
		snapshot.Nodes = append(snapshot.Nodes, domain.TopologyNode{
			NodeID: node.NodeID,
			Name:   node.NodeName,
			Type:   node.NodeType,
		})
	}
	for _, line := range result.Lines {
		snapshot.Edges = append(snapshot.Edges, domain.TopologyEdge{
			From: line.FromNode,
			To:   line.ToNode,
		})
	}
	return snapshot, nil
}

// resolveAKSKRegionProject 是 AKSK 凭据 + 首 region + project_id 的共享解析路径
// （与 searchLogsLTS 同口径：平台查询无 region 字段时取账号首个 region）。
func (a *Adapter) resolveAKSKRegionProject(ctx context.Context, pctx domain.ProviderContext) (AKSKCredential, string, string, error) {
	cred, err := a.credentials.ResolveAKSK(ctx, pctx.Account)
	if err != nil {
		return AKSKCredential{}, "", "", err
	}
	region := ""
	if len(pctx.Account.Regions) > 0 {
		region = strings.TrimSpace(pctx.Account.Regions[0])
	}
	cfg := obsapp.ParseSyncModeConfig(pctx.Account.ExtraConfig)
	projectID := cfg.ResolveProjectID(region, strings.TrimSpace(pctx.Account.ProjectID))
	if projectID == "" {
		return AKSKCredential{}, "", "", apperr.New(apperr.CodeInvalidArgument, "project_id is required")
	}
	return cred, region, projectID, nil
}
