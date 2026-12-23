package application

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/inspection/domain"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/734965549/aiops/pkg/metricstats"
)

const (
	// trendWindowSeconds 趋势类检查的长窗：覆盖两个完整周周期附近，
	// 7 天 × 小时级 = 168 点，兼顾周期性与容量趋势且远低于 1440 点上限。
	trendWindowSeconds = 7 * 24 * 3600
	trendPeriodSeconds = 3600
	// maxEvidenceSeriesPoints 是证据摘要中保留的曲线点上限（前端展示/Prompt 预算）。
	maxEvidenceSeriesPoints = 168
	// maxContextEdges 是拓扑上下文行引用的边数上限。
	maxContextEdges = 6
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
		isTrend := domain.IsTrendCheck(input.Check)
		queryFrom, queryTo, period := from, to, 60
		if isTrend {
			// 趋势检查固定 7 天小时级窗口；以窗口结束时间为锚，覆盖完整周周期。
			if queryTo <= 0 {
				queryTo = time.Now().Unix()
			}
			queryFrom = queryTo - trendWindowSeconds
			period = trendPeriodSeconds
		}
		res, err := a.obs.QueryMetrics(ctx, obsActor, obsdomain.MetricQuery{
			AccountID: accountID, Provider: provider, Region: region,
			Namespace: namespace, Metric: metric, Dimensions: input.Dimensions,
			From: queryFrom, To: queryTo, Period: period,
			AllowLongWindow: isTrend,
		})
		if err != nil {
			return nil, err
		}
		if res == nil {
			return nil, apperr.New(apperr.CodeInternal, "metrics query returned empty result")
		}
		maxVal := maxMetricValue(res.Series)
		threshold, operator := metricThresholdForCheck(input.Check)
		series := firstNonEmptySeries(res.Series)
		unit := ""
		var stats *metricstats.Stats
		var points []metricstats.Point
		if series != nil {
			unit = strings.TrimSpace(series.Unit)
			points = make([]metricstats.Point, 0, len(series.Points))
			for _, p := range series.Points {
				points = append(points, metricstats.Point{TS: p.TS, Value: p.Value})
			}
			opts := metricstats.Options{
				Operator: operator, Threshold: threshold, HasThreshold: threshold > 0,
				PeriodSeconds: period,
			}
			if isTrend {
				opts.CapacityThreshold = 100
				opts.CapacityHorizonHours = 7 * 24
			}
			st := metricstats.Summarize(points, opts)
			stats = &st
		}
		return &EvidenceSummary{
			Check: input.Check, Type: "metrics", EvidenceID: res.EvidenceID,
			Metric: metric, Unit: unit, MaxValue: maxVal, DimensionTarget: input.DimensionTarget,
			Stats: stats, Series: metricstats.Downsample(points, maxEvidenceSeriesPoints),
			Threshold: threshold, Operator: operator,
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

// CollectContextEvidence 采集巡检上下文证据：按应用读取服务调用拓扑快照，
// 形成拓扑上下文行进入 AI 分析输入（规则路径跳过，不参与阈值判定）。
// 查询失败只记日志不阻断巡检主链。
func (a *EvidenceAnalyzer) CollectContextEvidence(ctx context.Context, actor Actor, input ContextEvidenceInput) ([]EvidenceSummary, error) {
	if a == nil || a.obs == nil {
		return nil, nil
	}
	from, to := input.From, input.To
	if to <= from {
		from, to = defaultTimeWindow()
	}
	obsActor := obsapp.Actor{UserID: actor.UserID, DisplayName: actor.DisplayName}
	out := make([]EvidenceSummary, 0, len(input.ApplicationIDs))
	seen := map[string]bool{}
	for _, appID := range input.ApplicationIDs {
		appID = strings.TrimSpace(appID)
		if appID == "" || seen[appID] || strings.HasPrefix(appID, "cloud-") {
			continue
		}
		seen[appID] = true
		if len(out) >= 8 {
			break
		}
		res, err := a.obs.QueryTopology(ctx, obsActor, obsdomain.TopologyQuery{
			AccountID: input.AccountID, Provider: input.Provider,
			ApplicationID: appID, From: from, To: to,
		})
		if err != nil {
			logger.From(ctx).Warn("inspection call topology evidence failed",
				logger.String("application_id", appID), logger.Error(err))
			continue
		}
		if res == nil {
			continue
		}
		out = append(out, EvidenceSummary{
			Type: "topology", EvidenceID: res.EvidenceID,
			Context: formatCallTopologyContext(appID, res.Topology),
		})
	}
	return out, nil
}

// formatCallTopologyContext 把服务调用拓扑压缩为脱敏可读上下文行。
// 不输出 IP/凭据；仅节点名、调用量与聚合错误率/延迟。
func formatCallTopologyContext(appID string, snapshot obsdomain.TopologySnapshot) string {
	nodes := snapshot.Nodes
	edges := snapshot.Edges
	if len(nodes) == 0 && len(edges) == 0 {
		return fmt.Sprintf("应用 %s 服务调用拓扑：窗口内无节点或边", appID)
	}
	nameByID := make(map[string]string, len(nodes))
	for _, n := range nodes {
		if n.NodeID != "" {
			nameByID[n.NodeID] = n.Name
		}
	}
	label := func(id string) string {
		if name, ok := nameByID[id]; ok && name != "" {
			return name
		}
		return id
	}
	parts := make([]string, 0, maxContextEdges)
	for _, e := range edges {
		if len(parts) >= maxContextEdges {
			break
		}
		item := fmt.Sprintf("%s->%s(calls=%d", label(e.From), label(e.To), e.CallCount)
		if e.ErrorRate > 0 {
			item += fmt.Sprintf(",err=%.2f%%", e.ErrorRate*100)
		}
		item += ")"
		parts = append(parts, item)
	}
	context := fmt.Sprintf("应用 %s 服务调用拓扑：节点 %d，边 %d", appID, len(nodes), len(edges))
	if len(parts) > 0 {
		context += "；" + strings.Join(parts, "；")
	}
	if len(edges) > len(parts) {
		context += fmt.Sprintf("；等 %d 条边", len(edges))
	}
	return context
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
	case "metrics.cpu_trend", "metrics.memory_trend", "metrics.disk_trend":
		return analyzeMetricTrend(check, ev, ref)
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

// analyzeMetricTrend 对 7 天小时级曲线做趋势隐患判定：
// 持续攀升、基线偏离、周期性越限与容量耗尽预测。只有命中至少一种
// 隐患信号才产出 finding，避免把平稳曲线报成问题。
func analyzeMetricTrend(check string, ev EvidenceSummary, ref []string) *AnalysisResult {
	st := ev.Stats
	if st == nil || st.PointCount < 3 {
		return nil
	}
	label := trendMetricLabel(check)
	warning := ev.Threshold
	if warning <= 0 {
		warning = 70
	}
	var signals []string
	risk := "medium"
	high := false
	primary := ""

	if st.SustainedRise && st.Trend == "rising" {
		signals = append(signals, fmt.Sprintf("线性斜率 %+.2f%%/小时（R²=%.2f），末值较基线上升 %.1f%%",
			st.SlopePerHour, st.R2, st.BaselineDeviationRatio*100))
		primary = "持续攀升"
		if st.Last >= 85 {
			high = true
		}
	} else if st.Trend == "rising" && st.BaselineDeviationRatio >= 0.2 {
		signals = append(signals, fmt.Sprintf("末值较基线上升 %.1f%%（斜率 %+.2f%%/小时）",
			st.BaselineDeviationRatio*100, st.SlopePerHour))
		if primary == "" {
			primary = "基线偏离"
		}
	}
	if st.Periodic {
		signals = append(signals, fmt.Sprintf("阈值 %g%% 在 %d 天内出现 %d 次越限（越限占比 %.1f%%，高峰时段 %s）",
			warning, st.BreachDays, st.BreachEpisodes, st.BreachRatio*100, formatHours(st.BreachTopHours)))
		if primary == "" {
			primary = "周期性越限"
		}
		if st.BreachDays >= 5 && st.BreachRatio >= 0.15 {
			high = true
		}
	}
	if st.HoursToThreshold > 0 {
		signals = append(signals, fmt.Sprintf("按当前线性趋势约 %.1f 小时后达到 %g%% 容量目标（预测时间 %s）",
			st.HoursToThreshold, st.CapacityThreshold, metricstats.LocalTime(st.PredictedExhaustAt, nil)))
		primary = "容量即将耗尽"
		if st.HoursToThreshold <= 72 {
			high = true
		}
	}
	if len(signals) == 0 && math.Abs(st.BaselineDeviationRatio) >= 0.3 && st.PointCount >= 24 {
		signals = append(signals, fmt.Sprintf("末值 %.2f 相对基线 %.2f 偏离 %.1f%%（斜率 %+.2f%%/小时，R²=%.2f）",
			st.Last, st.Baseline, st.BaselineDeviationRatio*100, st.SlopePerHour, st.R2))
		primary = "基线偏离"
	}
	if len(signals) == 0 {
		return nil
	}
	if primary == "" {
		primary = "趋势异常"
	}
	if high {
		risk = "high"
	}
	summary := fmt.Sprintf("%s 7 天趋势隐患：%s", label, primary)
	detail := fmt.Sprintf("7 天窗口共 %d 点，首值 %.2f%% → 末值 %.2f%%，峰值 %.2f%%（%s），均值 %.2f%%，P95 %.2f%%；%s",
		st.PointCount, st.First, st.Last, st.Peak, st.PeakAtLocal, st.Avg, st.P95, strings.Join(signals, "；"))
	confidence := 0.78
	if !st.SustainedRise && st.Periodic {
		confidence = 0.74
	}
	if st.HoursToThreshold > 0 && st.R2 >= 0.7 {
		confidence = 0.82
	}
	uncertainty := "基于 7 天小时级曲线与线性拟合；未结合业务容量规划、变更与相邻资源交叉确认，容量预测为趋势外推"
	return newAnalysis(check, ev.Service, risk, summary, detail, ref, confidence, uncertainty)
}

func trendMetricLabel(check string) string {
	switch check {
	case domain.CheckMetricsCPUTrend:
		return "CPU"
	case domain.CheckMetricsMemoryTrend:
		return "内存"
	case domain.CheckMetricsDiskTrend:
		return "磁盘"
	default:
		return "资源"
	}
}

func formatHours(hours []int) string {
	if len(hours) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(hours))
	for _, h := range hours {
		parts = append(parts, fmt.Sprintf("%02d:00", h))
	}
	return strings.Join(parts, "/")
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
	draft := RecommendationDraft{
		Title:              summary,
		Reason:             detail,
		SuggestedAction:    suggestedActionFor(category),
		RiskLevel:          recRisk,
		CanCreateExecution: canExec,
		Confidence:         confidence,
		Uncertainty:        uncertainty,
	}
	applySolutionTemplate(&draft, category)
	return &AnalysisResult{
		Category: category, RiskLevel: risk, Summary: summary, Detail: detail,
		AffectedResources: affected,
		EvidenceRefs:      refs, Confidence: confidence, Uncertainty: uncertainty,
		Recommendations: []RecommendationDraft{draft},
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
	case "metrics.cpu_trend", "metrics.memory_trend", "metrics.disk_trend":
		return "复核 7 天曲线趋势与峰谷，排查驱动因素并评估扩容/规格升级/负载治理方案"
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
// 率），延迟与日志类建议保持人工排查。趋势类检查复用同指标只读诊断任务。
func canCreateExecutionForCheck(check string) bool {
	switch check {
	case "metrics.cpu", "metrics.memory", "metrics.disk", "traces.error_rate",
		"metrics.cpu_trend", "metrics.memory_trend", "metrics.disk_trend":
		return true
	default:
		return false
	}
}

func metricForCheck(check string) string {
	switch check {
	case "metrics.cpu", "metrics.cpu_trend":
		return "cpu_util"
	case "metrics.memory", "metrics.memory_trend":
		return "mem_util"
	case "metrics.disk", "metrics.disk_trend":
		return "disk_util"
	default:
		return "cpu_util"
	}
}

// metricThresholdForCheck 返回规则分析使用的阈值口径：普通检查沿用既有
// 告警阈值；趋势检查使用预警线（低于告警阈值）提前识别隐患。
func metricThresholdForCheck(check string) (threshold float64, operator string) {
	switch check {
	case "metrics.cpu":
		return 80, ">"
	case "metrics.memory":
		return 75, ">"
	case "metrics.disk":
		return 70, ">"
	case "metrics.cpu_trend":
		return 70, ">"
	case "metrics.memory_trend":
		return 70, ">"
	case "metrics.disk_trend":
		return 70, ">"
	default:
		return 0, ""
	}
}

func firstNonEmptySeries(series []obsdomain.MetricSeries) *obsdomain.MetricSeries {
	for i := range series {
		if len(series[i].Points) > 0 {
			return &series[i]
		}
	}
	return nil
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
