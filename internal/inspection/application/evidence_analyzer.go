package application

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/734965549/aiops/internal/inspection/domain"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// EvidenceAnalyzer 基于 Observability 证据链做规则分析。
//
// fake 与真实 provider 数据都要经过同一条脱敏证据链；后续可替换成 AI Agent，但不能绕过凭据与执行边界。
type EvidenceAnalyzer struct {
	obs ObservabilityQueryPort
}

func NewEvidenceAnalyzer(obs ObservabilityQueryPort) *EvidenceAnalyzer {
	return &EvidenceAnalyzer{obs: obs}
}

func (a *EvidenceAnalyzer) CollectEvidence(ctx context.Context, actor Actor, input CheckEvidenceInput) (*EvidenceSummary, error) {
	if a == nil || a.obs == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "observability port is not configured")
	}
	if !domain.IsSupportedCheck(input.Check) {
		return nil, apperr.Newf(apperr.CodeInvalidArgument, "%s: %s", domain.ErrUnsupportedCheck, input.Check)
	}
	from, to := input.From, input.To
	if to <= from {
		from, to = defaultTimeWindow()
	}
	obsActor := obsapp.Actor{UserID: actor.UserID, DisplayName: actor.DisplayName}
	provider := strings.TrimSpace(input.Provider)
	accountID := strings.TrimSpace(input.AccountID)
	// 3.7d 范围真实化：region/service 不再由分析器臆造默认值——空 region
	// 按 provider 语义透传（华为 CES 缺 region 会自然失败并如实记录），
	// 服务依赖型检查在无服务归因时显式失败，不得再用占位服务名伪造证据。
	region := strings.TrimSpace(input.Region)
	service := strings.TrimSpace(input.Service)

	switch {
	case strings.HasPrefix(input.Check, "metrics."):
		metric := metricForCheck(input.Check)
		// 批次 N7：namespace/dimensions 由编排层按 CMDB 资源解析透传；
		// 缺省 namespace 保持 SYS.ECS 兼容。空 dimensions 由编排层决定是否
		// 发起查询（诚实缺失语义在 run 层，不在分析器内臆造）。
		namespace := strings.TrimSpace(input.Namespace)
		if namespace == "" {
			namespace = "SYS.ECS"
		}
		res, err := a.obs.QueryMetrics(ctx, obsActor, obsdomain.MetricQuery{
			AccountID: accountID, Provider: provider, Region: region,
			Namespace: namespace, Metric: metric, Dimensions: input.Dimensions,
			From: from, To: to, Period: 60,
		})
		if err != nil {
			return nil, err
		}
		if res == nil {
			return nil, apperr.New(apperr.CodeInternal, "metrics query returned empty result")
		}
		maxVal := maxMetricValue(res.Series)
		return &EvidenceSummary{
			Check: input.Check, Type: "metrics", EvidenceID: res.EvidenceID,
			Metric: metric, MaxValue: maxVal, DimensionTarget: input.DimensionTarget,
		}, nil
	case input.Check == "traces.latency" || input.Check == "traces.error_rate":
		if service == "" {
			return nil, apperr.New(apperr.CodeInvalidArgument, "no_verified_service_names: trace evidence requires a resolved service target")
		}
		res, err := a.obs.QueryTraces(ctx, obsActor, obsdomain.TraceQuery{
			AccountID: accountID, Provider: provider, Service: service,
			ErrorOnly: input.Check == "traces.error_rate", MinLatencyMS: 500,
			From: from, To: to, Limit: 50,
		})
		if err != nil {
			return nil, err
		}
		if res == nil {
			return nil, apperr.New(apperr.CodeInternal, "trace query returned empty result")
		}
		errCount := 0
		for _, sp := range res.Spans {
			if sp.Error {
				errCount++
			}
		}
		return &EvidenceSummary{
			Check: input.Check, Type: "traces", EvidenceID: res.EvidenceID, Service: service,
			SpanCount: len(res.Spans), ErrorSpans: errCount,
		}, nil
	case input.Check == "logs.error_burst":
		if service == "" {
			return nil, apperr.New(apperr.CodeInvalidArgument, "no_verified_service_names: log evidence requires a resolved service target")
		}
		res, err := a.obs.SearchLogs(ctx, obsActor, obsdomain.LogQuery{
			AccountID: accountID, Provider: provider, Service: service,
			Keyword: "error", From: from, To: to, Limit: 100,
		})
		if err != nil {
			return nil, err
		}
		if res == nil {
			return nil, apperr.New(apperr.CodeInternal, "log search returned empty result")
		}
		return &EvidenceSummary{Check: input.Check, Type: "logs", EvidenceID: res.EvidenceID, Service: service, EntryCount: len(res.Entries)}, nil
	default:
		return nil, apperr.Newf(apperr.CodeInvalidArgument, "unsupported check: %s", input.Check)
	}
}

func (a *EvidenceAnalyzer) Analyze(_ context.Context, checks []string, evidence []EvidenceSummary) (*AnalysisOutcome, error) {
	for _, check := range checks {
		if !domain.IsSupportedCheck(check) {
			return nil, apperr.Newf(apperr.CodeInvalidArgument, "%s: %s", domain.ErrUnsupportedCheck, check)
		}
	}
	// 3.7d：按证据条目逐个分析。多服务 fleet 下同一 check 对每个服务归因一份
	// 证据，按 check 塌缩会静默丢弃除最后一份外的全部证据——改为逐条评估，
	// 每个受影响服务独立产出 finding（归因保真）。证据缺失的 check 不产出。
	inChecks := map[string]bool{}
	for _, check := range checks {
		inChecks[check] = true
	}
	var out []AnalysisResult
	for _, ev := range evidence {
		key := ev.Check
		if key == "" {
			key = ev.Type
		}
		if len(inChecks) > 0 && !inChecks[key] {
			continue
		}
		if ar := analyzeCheck(key, ev); ar != nil {
			out = append(out, *ar)
		}
	}
	return &AnalysisOutcome{Results: out, Mode: AnalysisModeRule}, nil
}

func analyzeCheck(check string, ev EvidenceSummary) *AnalysisResult {
	ref := []string{ev.EvidenceID}
	switch check {
	case "metrics.cpu":
		if ev.MaxValue >= 80 {
			return newAnalysis(check, ev.Service, "high", "CPU 利用率偏高",
				fmt.Sprintf("最近窗口 CPU 峰值 %.1f%%，超过 80%% 阈值", ev.MaxValue),
				ref, 0.85, "基于单指标阈值规则；未关联变更事件与多维度交叉验证")
		}
		if ev.MaxValue >= 60 {
			return newAnalysis(check, ev.Service, "medium", "CPU 利用率需关注",
				fmt.Sprintf("最近窗口 CPU 峰值 %.1f%%，处于 60-80%% 区间", ev.MaxValue),
				ref, 0.72, "阈值规则检测；建议结合业务峰值与历史基线进一步确认")
		}
	case "metrics.memory":
		if ev.MaxValue >= 75 {
			return newAnalysis(check, ev.Service, "high", "内存利用率偏高",
				fmt.Sprintf("最近窗口内存峰值 %.1f%%", ev.MaxValue),
				ref, 0.82, "单指标规则；未排除缓存占用导致的正常高水位")
		}
	case "metrics.disk":
		if ev.MaxValue >= 70 {
			return newAnalysis(check, ev.Service, "medium", "磁盘利用率需关注",
				fmt.Sprintf("最近窗口磁盘峰值 %.1f%%", ev.MaxValue),
				ref, 0.7, "需确认是否为日志或临时文件增长")
		}
	case "traces.error_rate":
		if ev.ErrorSpans > 0 {
			return newAnalysis(check, ev.Service, "high", "链路错误 Span 检出",
				fmt.Sprintf("窗口内检出 %d 个错误 Span（共 %d 条）", ev.ErrorSpans, ev.SpanCount),
				ref, 0.88, "基于 error_only 采样；完整根因需结合日志与拓扑")
		}
	case "traces.latency":
		if ev.SpanCount > 0 {
			return newAnalysis(check, ev.Service, "medium", "高延迟链路样本存在",
				fmt.Sprintf("检出 %d 条高延迟 Span 样本", ev.SpanCount),
				ref, 0.65, "仅采样高延迟 Span；P99 基线未纳入本阶段分析")
		}
	case "logs.error_burst":
		if ev.EntryCount >= 2 {
			return newAnalysis(check, ev.Service, "medium", "错误日志条目增多",
				fmt.Sprintf("窗口内匹配 error 关键词的日志摘要 %d 条", ev.EntryCount),
				ref, 0.75, "日志为脱敏摘要；完整堆栈需运维在源系统确认")
		}
	}
	return nil
}

func newAnalysis(category, service, risk, summary, detail string, refs []string, confidence float64, uncertainty string) *AnalysisResult {
	canExec := canCreateExecutionForCheck(category)
	recRisk := risk
	if canExec && (risk == "high" || risk == "critical") {
		recRisk = "medium" // 建议转执行默认不直接高风险自动执行
	}
	// 3.7d：受影响资源只登记证据真实归因的服务；namespace 级指标证据无
	// 服务维度时保持空集，不再伪造占位服务名。
	affected := []AffectedResourceDTO{}
	if service != "" {
		affected = append(affected, AffectedResourceDTO{Type: "service", ID: service, Name: service})
	}
	return &AnalysisResult{
		Category: category, RiskLevel: risk, Summary: summary, Detail: detail,
		AffectedResources: affected,
		EvidenceRefs:      refs, Confidence: confidence, Uncertainty: uncertainty,
		Recommendations: []RecommendationDraft{{
			Title:              summary,
			Reason:             detail,
			SuggestedAction:    suggestedActionFor(category),
			RiskLevel:          recRisk,
			CanCreateExecution: canExec,
			Confidence:         confidence,
			Uncertainty:        uncertainty,
		}},
	}
}

func suggestedActionFor(category string) string {
	switch category {
	case "metrics.cpu":
		return "排查 CPU 热点进程，必要时创建只读诊断任务采集 top/ps 快照"
	case "metrics.memory":
		return "检查内存泄漏或大对象缓存，必要时创建只读诊断任务采集内存摘要"
	case "metrics.disk":
		return "检查磁盘占用目录，必要时创建只读 df/du 诊断任务"
	case "traces.error_rate":
		return "定位错误 Span 对应服务与依赖，结合日志进一步分析"
	case "traces.latency":
		return "分析慢调用链路与下游依赖延迟"
	case "logs.error_burst":
		return "在源日志系统查看 error 堆栈并关联最近变更"
	default:
		return "进一步人工排查"
	}
}

// canCreateExecutionForCheck 巡检建议可转执行的检查项表——规则路径与 AI
// 路径共用同一来源；可执行语义只允许只读诊断类检查（cpu/memory/disk/error
// 率），延迟与日志类建议保持人工排查。
func canCreateExecutionForCheck(check string) bool {
	switch check {
	case "metrics.cpu", "metrics.memory", "metrics.disk", "traces.error_rate":
		return true
	default:
		return false
	}
}

func metricForCheck(check string) string {
	switch check {
	case "metrics.cpu":
		return "cpu_util"
	case "metrics.memory":
		return "mem_util"
	case "metrics.disk":
		return "disk_util"
	default:
		return "cpu_util"
	}
}

func maxMetricValue(series []obsdomain.MetricSeries) float64 {
	max := 0.0
	for _, s := range series {
		for _, p := range s.Points {
			max = math.Max(max, p.Value)
		}
	}
	return max
}
