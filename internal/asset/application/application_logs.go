// 应用日志查询编排（批次 K6）：应用 -> 已验证观测服务名 -> 日志账号解析 -> 观测查询端口。
// 与资源日志查询共享 queryMergedServiceLogs 核心编排，资源版仅多 resource -> app 一跳。
// 口径见 ops/cloud-observability-contract.md「应用日志查询」。
package application

import (
	"context"
	"strings"

	apperr "github.com/734965549/aiops/pkg/errors"
)

// ApplicationLogsResult 应用日志端点响应（字段与资源级同构，以 application_id 标识主体）。
type ApplicationLogsResult struct {
	ApplicationID     string               `json:"application_id"`
	Window            string               `json:"window"`
	Degraded          bool                 `json:"degraded"`
	Reason            string               `json:"reason,omitempty"`
	TruncatedServices bool                 `json:"truncated_services"`
	Entries           []ResourceLogEntry   `json:"entries"`
	ServiceErrors     []ResourceServiceErr `json:"service_errors,omitempty"`
}

// QueryApplicationLogs 应用直达日志查询；应用不存在返回 404（错误而非降级）。
func (s *AssetService) QueryApplicationLogs(ctx context.Context, userID, applicationID, window, keyword string, limit int) (*ApplicationLogsResult, error) {
	if s == nil || s.apps == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	if s.logsQuery == nil || s.logsAccounts == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "application logs query is not enabled")
	}
	window = strings.TrimSpace(window)
	if window == "" {
		window = "1h"
	}
	dur, ok := resourceMetricsWindows[window]
	if !ok {
		return nil, apperr.New(apperr.CodeInvalidArgument, "invalid window; allowed: 1h/6h/24h")
	}
	if limit <= 0 {
		limit = defaultLogLimit
	}
	if limit > maxResourceLogLimit {
		limit = maxResourceLogLimit
	}
	out := &ApplicationLogsResult{ApplicationID: applicationID, Window: window, Entries: []ResourceLogEntry{}}

	app, err := s.apps.GetByID(ctx, strings.TrimSpace(applicationID))
	if err != nil {
		return nil, wrapAssetError(err, "load application failed")
	}

	merged, err := s.queryMergedServiceLogs(ctx, userID, verifiedServiceNames(app), dur, keyword, limit)
	if err != nil {
		return nil, err
	}
	out.Degraded = merged.degraded
	out.Reason = merged.reason
	out.TruncatedServices = merged.truncatedServices
	out.Entries = merged.entries
	out.ServiceErrors = merged.serviceErrors
	return out, nil
}
