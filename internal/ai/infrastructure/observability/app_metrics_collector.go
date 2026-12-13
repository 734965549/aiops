package observability

import (
	"context"
	"sort"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
)

// 应用指标证据采集（证据完备性 P1-6，design L8/§7.2 app.metrics.query）：
// 按工作负载 k8s 资源属性过滤查询 OTel 管道入 SigNoz/Prometheus 的连接池/JVM 线程指标。
//
// 后端选择语义：与应用日志/调用链同一约定——不跨账号合并证据，
// 只选择第一个当前用户可访问且返回真实序列的后端。
// 云厂商后端（huawei CES） namespace 语义是云资源指标，不含 hikaricp/jvm 应用指标，
// 查询必然空转，按 provider 显式排除；signoz/prometheus 是 OTel 生态应用指标后端。
//
// 诚实边界：OTel 管道在真实实例上的指标命名与资源属性形态未经校准（与 E13 同类），
// 查询无序列时以 limitation 如实呈现，不得把空结果伪装成"连接池无压力"。
const (
	defaultAppMetricsTimeout   = 30 * time.Second
	appMetricsCollectionSource = "observability_app_metrics"
	// appMetricsMaxSeries 是单次证据快照保留的序列统计上限（标签爆炸防御）。
	appMetricsMaxSeries = 20
	// limitationAppMetricsNoSeries 表示后端查询成功但窗口内无序列——
	// 可能是工作负载无 OTel 指标管道或命名形态未校准，如实登记不臆造。
	limitationAppMetricsNoSeries = "no_series_for_workload_scope"
)

// AppMetricsAccountLister 发现具备 metrics 查询能力的 integration 账号。
type AppMetricsAccountLister interface {
	ListMetricsAccounts(ctx context.Context) ([]obsdomain.AccountSnapshot, error)
}

// AppMetricsSearcher 是采集器依赖的最小指标查询面，由 observability QueryService 实现。
type AppMetricsSearcher interface {
	QueryMetrics(ctx context.Context, actor obsapp.Actor, q obsdomain.MetricQuery) (*obsapp.MetricQueryResult, error)
}

// appMetricsBackendProviders 是应用指标采集接受的 provider 集合。
var appMetricsBackendProviders = map[string]bool{"signoz": true, "prometheus": true}

type ApplicationMetricsCollector struct {
	accounts AppMetricsAccountLister
	query    AppMetricsSearcher
	access   aiapp.AccountAccessAuthorizer
	timeout  time.Duration
}

func NewApplicationMetricsCollector(accounts AppMetricsAccountLister, query AppMetricsSearcher, access aiapp.AccountAccessAuthorizer, timeout time.Duration) *ApplicationMetricsCollector {
	if timeout <= 0 {
		timeout = defaultAppMetricsTimeout
	}
	return &ApplicationMetricsCollector{accounts: accounts, query: query, access: access, timeout: timeout}
}

var _ aiapp.ApplicationMetricsEvidencePort = (*ApplicationMetricsCollector)(nil)

func (c *ApplicationMetricsCollector) CollectApplicationMetrics(ctx context.Context, userID string, q aiapp.ApplicationMetricsCollectQuery) (*aiapp.ApplicationMetricsEvidenceResult, error) {
	if c != nil && c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	result := &aiapp.ApplicationMetricsEvidenceResult{
		Status:           aiapp.EvidenceStatusError,
		SchemaVersion:    aiapp.ApplicationMetricsEvidenceSchemaV1,
		CollectionSource: appMetricsCollectionSource,
		Metric:           strings.ToLower(strings.TrimSpace(q.Metric)),
		WorkloadNamespace: q.WorkloadScope.Namespace,
		WorkloadKind:      q.WorkloadScope.WorkloadKind,
		WorkloadName:      q.WorkloadScope.WorkloadName,
		WindowStart:       q.From,
		WindowEnd:         q.To,
	}
	if c == nil || c.accounts == nil || c.query == nil {
		result.Reason = "application metrics collector is not configured"
		return result, nil
	}
	if result.Metric == "" {
		result.Status = aiapp.EvidenceStatusSkipped
		result.Reason = "metric is required"
		return result, nil
	}
	attrs := q.WorkloadScope.ResourceAttributes()
	if len(attrs) == 0 {
		result.Status = aiapp.EvidenceStatusSkipped
		result.Reason = "workload scope has no usable k8s resource attributes"
		return result, nil
	}
	if q.From <= 0 || q.To <= q.From {
		result.Status = aiapp.EvidenceStatusSkipped
		result.Reason = "invalid time window"
		return result, nil
	}
	accounts, err := c.accounts.ListMetricsAccounts(ctx)
	if err != nil {
		result.Reason = evidenceErrorReason(err, "list metrics integration accounts failed")
		return result, nil
	}
	// 只保留 OTel 生态后端；键序稳定保证证据哈希与测试确定性。
	candidates := make([]obsdomain.AccountSnapshot, 0, len(accounts))
	for _, account := range accounts {
		if appMetricsBackendProviders[strings.ToLower(strings.TrimSpace(account.Provider))] {
			candidates = append(candidates, account)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].AccountID != candidates[j].AccountID {
			return candidates[i].AccountID < candidates[j].AccountID
		}
		return candidates[i].Provider < candidates[j].Provider
	})
	accessible := make([]obsdomain.AccountSnapshot, 0, len(candidates))
	deniedAccounts := 0
	for _, account := range candidates {
		if c.access != nil && strings.TrimSpace(userID) != "" {
			ref := aiapp.AccountRef{AccountID: account.AccountID, OwnerTeam: account.OwnerTeam, Regions: append([]string(nil), account.Regions...)}
			if err := c.access.Authorize(ctx, userID, ref); err != nil {
				deniedAccounts++
				continue
			}
		}
		accessible = append(accessible, account)
	}
	if len(accessible) == 0 {
		if deniedAccounts > 0 {
			result.Status = aiapp.EvidenceStatusPermissionDenied
			result.Reason = "no access to metrics integration accounts"
			return result, nil
		}
		result.Status = aiapp.EvidenceStatusUnsupported
		result.Reason = "no accessible signoz/prometheus metrics integration account configured"
		return result, nil
	}
	period := q.Period
	if period <= 0 {
		period = 60
		if q.To-q.From > 3600 {
			period = 300
		}
	}
	var firstErr string
	queried := false
	for _, account := range accessible {
		out, err := c.query.QueryMetrics(ctx, obsapp.Actor{UserID: strings.TrimSpace(userID)}, obsdomain.MetricQuery{
			AccountID: account.AccountID, Provider: account.Provider,
			Metric: result.Metric, Dimensions: attrs,
			From: q.From, To: q.To, Period: period,
			Aggregator: q.Aggregator,
		})
		if err != nil {
			if firstErr == "" {
				firstErr = evidenceErrorReason(err, "application metrics query failed")
			}
			result.CollectionErrors = append(result.CollectionErrors, account.Provider+":"+evidenceErrorReason(err, "metrics query failed"))
			continue
		}
		queried = true
		if out == nil || len(out.Series) == 0 {
			continue
		}
		stats := make([]aiapp.ApplicationMetricSeriesStat, 0, len(out.Series))
		totalPoints := 0
		for _, series := range out.Series {
			stat := summarizeMetricSeries(result.Metric, series.Labels, series.Points)
			totalPoints += stat.PointCount
			stats = append(stats, stat)
		}
		if totalPoints == 0 {
			continue
		}
		if len(stats) > appMetricsMaxSeries {
			stats = stats[:appMetricsMaxSeries]
			result.Truncated = true
		}
		result.Series = stats
		result.Provider = account.Provider
		result.Status = aiapp.EvidenceStatusOK
		return result, nil
	}
	// 无任何后端产出序列：查询成功的空结果与查询失败分开如实登记。
	if queried {
		result.Status = aiapp.EvidenceStatusOK
		result.Series = nil
		result.Limitations = append(result.Limitations, limitationAppMetricsNoSeries)
		return result, nil
	}
	result.Reason = firstErr
	if result.Reason == "" {
		result.Reason = "no metrics backend queried"
	}
	return result, nil
}

// summarizeMetricSeries 聚合单条序列的窗口统计；空点列返回零值统计。
func summarizeMetricSeries(metric string, labels map[string]string, points []obsdomain.MetricPoint) aiapp.ApplicationMetricSeriesStat {
	stat := aiapp.ApplicationMetricSeriesStat{Metric: metric, Labels: labels}
	if len(points) == 0 {
		return stat
	}
	stat.First = points[0].Value
	stat.Last = points[len(points)-1].Value
	stat.Peak = points[0].Value
	sum := 0.0
	count := 0
	for _, pt := range points {
		if pt.Value > stat.Peak {
			stat.Peak = pt.Value
			stat.PeakAt = pt.TS
		}
		sum += pt.Value
		count++
	}
	if count > 0 {
		stat.Avg = sum / float64(count)
	}
	stat.PointCount = count
	return stat
}
