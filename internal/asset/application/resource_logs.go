// 资源日志查询编排（批次 W7d）：资源 -> 应用观测服务名 -> 日志账号解析 -> 观测查询端口。
// 口径见 ops/cloud-observability-contract.md「资源日志查询」——不唯一绝不猜测。
package application

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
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

// serviceLogsOutcome 服务日志合并查询结果（资源/应用两级共享编排产物，批次 K6 提取）。
type serviceLogsOutcome struct {
	degraded          bool
	reason            string
	truncatedServices bool
	entries           []ResourceLogEntry
	serviceErrors     []ResourceServiceErr
}

// verifiedServiceNames 提取应用已验证观测服务名（非空去白）；
// UnverifiedServiceNames 层不参与日志/证据采集——该边界为契约级约束。
func verifiedServiceNames(app *domain.Application) []string {
	if app == nil {
		return nil
	}
	names := make([]string, 0, len(app.ObservabilityServiceNames))
	for _, name := range app.ObservabilityServiceNames {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			names = append(names, trimmed)
		}
	}
	return names
}

// queryMergedServiceLogs 服务名集合 -> 日志账号解析 -> 逐服务查询合并的核心编排。
// 降级语义与契约「资源/应用日志查询」一致；调用方仅补各自层级差异（资源版多 no_application）。
func (s *AssetService) queryMergedServiceLogs(ctx context.Context, userID string, serviceNames []string, dur time.Duration, keyword string, limit int) (*serviceLogsOutcome, error) {
	out := &serviceLogsOutcome{entries: []ResourceLogEntry{}}
	if len(serviceNames) == 0 {
		out.degraded = true
		out.reason = "no_service_name"
		return out, nil
	}

	accounts, err := s.logsAccounts.ListLogsCapableAccounts(ctx)
	if err != nil {
		return nil, wrapAssetError(err, "list logs capable accounts failed")
	}
	if len(accounts) == 0 {
		out.degraded = true
		out.reason = "no_logs_capable_account"
		return out, nil
	}
	if len(accounts) > 1 {
		out.degraded = true
		out.reason = "ambiguous_logs_account"
		return out, nil
	}

	if len(serviceNames) > maxLogServiceNames {
		serviceNames = serviceNames[:maxLogServiceNames]
		out.truncatedServices = true
	}

	now := time.Now()
	from := now.Add(-dur).Unix()
	to := now.Unix()
	for _, service := range serviceNames {
		entries, err := s.logsQuery.SearchResourceLogs(ctx, userID, ResourceLogQueryInput{
			AccountID: accounts[0],
			Service:   service,
			Keyword:   strings.TrimSpace(keyword),
			From:      from,
			To:        to,
			Limit:     limit,
		})
		if err != nil {
			out.serviceErrors = append(out.serviceErrors, ResourceServiceErr{Service: service, Reason: "query_failed"})
			continue
		}
		out.entries = append(out.entries, entries...)
	}
	// 多服务合并按时间倒序；总量截断到 limit。
	sort.Slice(out.entries, func(i, j int) bool { return out.entries[i].Timestamp > out.entries[j].Timestamp })
	if len(out.entries) > limit {
		out.entries = out.entries[:limit]
	}
	return out, nil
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
