// 资源日志查询编排（批次 W7d）：资源 -> 应用观测服务名 -> 日志账号解析 -> 观测查询端口。
// 口径见 ops/cloud-observability-contract.md「资源日志查询」——不唯一绝不猜测。
package application

import (
	"context"
	"sort"
	"strings"
	"time"

	apperr "github.com/734965549/aiops/pkg/errors"
)

const (
	maxLogServiceNames  = 3
	defaultLogLimit     = 100
	maxResourceLogLimit = 200
)

// LogsAccountPort 日志能力账号解析端口（integration 适配实现）。
type LogsAccountPort interface {
	// ListLogsCapableAccounts 返回 enabled 且声明 logs 能力的账号 ID 列表。
	ListLogsCapableAccounts(ctx context.Context) ([]string, error)
}

// ResourceLogsQueryPort 观测日志查询端口（observability 适配实现）。
type ResourceLogsQueryPort interface {
	SearchResourceLogs(ctx context.Context, userID string, q ResourceLogQueryInput) ([]ResourceLogEntry, error)
}

// ResourceLogQueryInput 跨模块端口入参。
type ResourceLogQueryInput struct {
	AccountID string
	Service   string
	Keyword   string
	From      int64
	To        int64
	Limit     int
}

// ResourceLogEntry 归一化日志条目（Service 标注来源，不做归属猜测）。
type ResourceLogEntry struct {
	Timestamp int64  `json:"timestamp"`
	Level     string `json:"level"`
	Service   string `json:"service"`
	Message   string `json:"message"`
	TraceID   string `json:"trace_id,omitempty"`
}

// ResourceLogsResult 端点响应。
type ResourceLogsResult struct {
	ResourceID        string               `json:"resource_id"`
	Window            string               `json:"window"`
	Degraded          bool                 `json:"degraded"`
	Reason            string               `json:"reason,omitempty"`
	TruncatedServices bool                 `json:"truncated_services"`
	Entries           []ResourceLogEntry   `json:"entries"`
	ServiceErrors     []ResourceServiceErr `json:"service_errors,omitempty"`
}

// ResourceServiceErr 单服务查询失败明细（不阻塞其它服务）。
type ResourceServiceErr struct {
	Service string `json:"service"`
	Reason  string `json:"reason"`
}

// QueryResourceLogs 解析服务名与账号并逐服务查询合并；整体不可查询时 Degraded=true。
func (s *AssetService) QueryResourceLogs(ctx context.Context, userID, resourceID, window, keyword string, limit int) (*ResourceLogsResult, error) {
	if s == nil || s.resources == nil || s.apps == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "asset service is not enabled")
	}
	if s.logsQuery == nil || s.logsAccounts == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "resource logs query is not enabled")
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
	out := &ResourceLogsResult{ResourceID: resourceID, Window: window, Entries: []ResourceLogEntry{}}

	resource, err := s.resources.GetByID(ctx, strings.TrimSpace(resourceID))
	if err != nil {
		return nil, wrapAssetError(err, "load resource failed")
	}
	app, err := s.apps.GetByID(ctx, resource.ApplicationID)
	if err != nil || app == nil {
		out.Degraded = true
		out.Reason = "no_application"
		return out, nil
	}
	serviceNames := make([]string, 0, len(app.ObservabilityServiceNames))
	for _, name := range app.ObservabilityServiceNames {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			serviceNames = append(serviceNames, trimmed)
		}
	}
	if len(serviceNames) == 0 {
		out.Degraded = true
		out.Reason = "no_service_name"
		return out, nil
	}

	accounts, err := s.logsAccounts.ListLogsCapableAccounts(ctx)
	if err != nil {
		return nil, wrapAssetError(err, "list logs capable accounts failed")
	}
	if len(accounts) == 0 {
		out.Degraded = true
		out.Reason = "no_logs_capable_account"
		return out, nil
	}
	if len(accounts) > 1 {
		out.Degraded = true
		out.Reason = "ambiguous_logs_account"
		return out, nil
	}

	if len(serviceNames) > maxLogServiceNames {
		serviceNames = serviceNames[:maxLogServiceNames]
		out.TruncatedServices = true
	}

	now := time.Now()
	from := now.Add(-dur).Unix()
	to := now.Unix()
	perServiceLimit := limit
	for _, service := range serviceNames {
		entries, err := s.logsQuery.SearchResourceLogs(ctx, userID, ResourceLogQueryInput{
			AccountID: accounts[0],
			Service:   service,
			Keyword:   strings.TrimSpace(keyword),
			From:      from,
			To:        to,
			Limit:     perServiceLimit,
		})
		if err != nil {
			out.ServiceErrors = append(out.ServiceErrors, ResourceServiceErr{Service: service, Reason: "query_failed"})
			continue
		}
		out.Entries = append(out.Entries, entries...)
	}
	// 多服务合并按时间倒序；总量截断到 limit。
	sort.Slice(out.Entries, func(i, j int) bool { return out.Entries[i].Timestamp > out.Entries[j].Timestamp })
	if len(out.Entries) > limit {
		out.Entries = out.Entries[:limit]
	}
	return out, nil
}
