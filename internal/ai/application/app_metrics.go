package application

import (
	"context"

	"github.com/734965549/aiops/internal/ai/evidence"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

// 应用指标证据（证据完备性 P1-6，design L8/§7.2 app.metrics.query）。
const (
	chatToolAppMetricsQuery = "app.metrics.query"

	ApplicationMetricsEvidenceSchemaV1 = evidence.ApplicationMetricsEvidenceSchemaV1
)

type (
	ApplicationMetricSeriesStat      = evidence.ApplicationMetricSeriesStat
	ApplicationMetricsEvidenceResult = evidence.ApplicationMetricsEvidenceResult
)

// ApplicationMetricsWhitelisted 暴露白名单判定供执行器/溯源校验与测试使用。
func ApplicationMetricsWhitelisted(name string) bool {
	return evidence.ApplicationMetricsWhitelisted(name)
}

// ApplicationMetricsCollectQuery 是一次应用指标采集输入：
// 工作负载范围（k8s 资源属性过滤）+ 白名单指标 + 窗口。
type ApplicationMetricsCollectQuery struct {
	Metric        string
	WorkloadScope ApplicationLogWorkloadScope
	From          int64
	To            int64
	// Period 是序列步长秒数；缺省按窗口自适应（采集器决定）。
	Period int
	// Aggregator 是时间聚合（avg/max/min/sum）；空默认 avg。
	Aggregator string
}

// ApplicationMetricsEvidencePort 应用指标采集端口（P1-6）。
// 实现负责：metrics 能力账号发现（signoz 类后端）、数据范围校验、
// 查询构造（k8s 资源属性过滤）、超时与降级；业务失败以 Result.Status 表达。
type ApplicationMetricsEvidencePort interface {
	CollectApplicationMetrics(ctx context.Context, userID string, q ApplicationMetricsCollectQuery) (*ApplicationMetricsEvidenceResult, error)
}

// SetDiagnosticAppMetrics 注入应用指标采集端口；nil 表示 app.metrics.query 不可用。
func (s *ChatService) SetDiagnosticAppMetrics(port ApplicationMetricsEvidencePort) {
	if s == nil {
		return
	}
	s.diagnosticAppMetrics = port
}

// cloneApplicationMetricsEvidence 复制证据结果，避免 finalize 污染采集器原始返回。
func cloneApplicationMetricsEvidence(in *ApplicationMetricsEvidenceResult) *ApplicationMetricsEvidenceResult {
	if in == nil {
		return nil
	}
	out := *in
	out.Series = append([]ApplicationMetricSeriesStat(nil), in.Series...)
	out.Limitations = append([]string(nil), in.Limitations...)
	out.CollectionErrors = append([]string(nil), in.CollectionErrors...)
	return &out
}

// finalizeApplicationMetricsEvidence 定稿应用指标证据：补齐元数据、签发 evidence_id
// 并 fail-closed 落库（与 trace/应用日志同一独立快照语义——未落库不进模型）。
func finalizeApplicationMetricsEvidence(ctx context.Context, store PostgresEvidenceStore, query PostgresEvidenceQuery, in *ApplicationMetricsEvidenceResult, maxBytes int) *ApplicationMetricsEvidenceResult {
	if in == nil {
		return nil
	}
	out := cloneApplicationMetricsEvidence(in)
	preparePostgresDimensionMetadata(ctx, &out.TraceID, &out.ResourceID, &out.InstanceID, &out.WindowStart, &out.WindowEnd, &out.CollectedAt, query)
	if out.SchemaVersion == "" {
		out.SchemaVersion = ApplicationMetricsEvidenceSchemaV1
	}
	if out.Status != EvidenceStatusOK {
		out.Series, out.RetainedCount, out.EvidenceID = nil, 0, ""
		return out
	}
	out.EvidenceID = "ev-" + uuid.NewString()
	out.OriginalCount = len(out.Series)
	out.RetainedCount = out.OriginalCount
	if maxBytes > 0 {
		if capped, overflow := capSeriesStatsBytes(out.Series, maxBytes); overflow {
			out.Series = capped
			out.RetainedCount = len(capped)
			out.Truncated = true
		}
	}
	if store == nil {
		return failApplicationMetricsEvidence(out, "application_metrics_snapshot_store_disabled")
	}
	if err := store.SaveApplicationMetrics(ctx, query, out); err != nil {
		logger.From(ctx).Warn("application metrics evidence snapshot persist failed",
			logger.String("evidence_id", out.EvidenceID), logger.Error(err))
		return failApplicationMetricsEvidence(out, "application_metrics_snapshot_persist_failed")
	}
	return out
}

// capSeriesStatsBytes 防御性序列数截断：白名单指标单查询序列数有限，
// 仅在标签爆炸（多 Pod 多实例）时截断保留前 N 条。
func capSeriesStatsBytes(series []ApplicationMetricSeriesStat, maxBytes int) ([]ApplicationMetricSeriesStat, bool) {
	const approxSeriesBytes = 256
	budget := maxBytes / approxSeriesBytes
	if budget < 1 {
		budget = 1
	}
	if len(series) <= budget {
		return series, false
	}
	return append([]ApplicationMetricSeriesStat(nil), series[:budget]...), true
}

func failApplicationMetricsEvidence(in *ApplicationMetricsEvidenceResult, reason string) *ApplicationMetricsEvidenceResult {
	in.Status, in.Reason = EvidenceStatusError, reason
	in.Series, in.RetainedCount, in.EvidenceID = nil, 0, ""
	return in
}
