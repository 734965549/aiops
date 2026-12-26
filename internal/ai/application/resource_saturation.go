package application

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/734965549/aiops/internal/ai/scenario/pglongtx"
	"github.com/734965549/aiops/pkg/logger"
)

// resourceSaturationViewSchemaVersion 标识送入模型的聚合视图；它不是独立快照，
// 逐指标证据仍以 ai.metric_evidence.v1 单独落库。
const resourceSaturationViewSchemaVersion = "ai.resource_saturation_view.v1"

// resourceSaturationMetricSpec 描述伴随资源证据的一个采集维度。
// RDS 场景的指标代码来自华为云 CES SYS.RDS；ECS 场景由 hostsat 场景包显式给出
// namespace/维度键/粒度（SYS 带外指标与 AGT agent 指标不可混用）。它们是可选证据：
// 单个失败只影响该维度，不阻断根因分类。
type resourceSaturationMetricSpec struct {
	Aspect        string
	Metric        string
	Namespace     string
	DimensionKeys []string
	Period        int
}

// postgresResourceSaturationMetrics 与 pglongtx.CompanionMetrics() 同源——
// 场景包是权威持有者（3.7b），此处同源转换供 postgres 专用 coverage/profile 键控。
var postgresResourceSaturationMetrics = func() []resourceSaturationMetricSpec {
	specs := pglongtx.CompanionMetrics()
	out := make([]resourceSaturationMetricSpec, 0, len(specs))
	for _, spec := range specs {
		out = append(out, resourceSaturationMetricSpec{Aspect: spec.Aspect, Metric: spec.Metric})
	}
	return out
}()

// resourceSaturationQueryPlan 是伴随指标采集计划：SkipReason 非空表示该维度
// 在编排层已判定不可定位，不应发起 provider 查询，但仍要留下 skipped 观测。
type resourceSaturationQueryPlan struct {
	Spec       resourceSaturationMetricSpec
	Query      MetricEvidenceQuery
	SkipReason string
}

// deriveResourceSaturationQueryPlans 复用告警已解析出的账号、项目、维度与窗口，
// 按场景伴随规格展开查询（3.7b 通用化：postgres/ECS 同一机械）。
// 伴随资源指标没有告警阈值，因此清空 threshold/operator，避免把告警阈值误套到伴随维度。
func deriveResourceSaturationQueryPlans(alert *AlertContext, specs []resourceSaturationMetricSpec, windows ...AnalysisWindow) ([]resourceSaturationQueryPlan, string) {
	base, skip := deriveMetricEvidenceQuery(alert)
	if skip != "" {
		return nil, skip
	}
	if len(windows) > 0 && windows[0].Valid() {
		base.From, base.To = windows[0].From, windows[0].To
		base.Period = fitMetricPeriodForWindow(base.Period, base.From, base.To)
	}
	plans := make([]resourceSaturationQueryPlan, 0, len(specs))
	for _, spec := range specs {
		plan := resourceSaturationQueryPlan{Spec: spec, Query: base}
		plan.Query.Metric = spec.Metric
		if namespace := strings.TrimSpace(spec.Namespace); namespace != "" {
			plan.Query.Namespace = namespace
		}
		if len(spec.DimensionKeys) > 0 {
			dimensions := make(map[string]string, len(spec.DimensionKeys))
			missing := []string{}
			for _, key := range spec.DimensionKeys {
				if value := strings.TrimSpace(base.Dimensions[key]); value != "" {
					dimensions[key] = value
				} else {
					missing = append(missing, key)
				}
			}
			plan.Query.Dimensions = dimensions
			if len(missing) > 0 {
				// 场景声明的必需维度缺失时，该伴随维度不可定位；保留 skipped 观测让覆盖度
				// 如实呈现 not_collected，而不是发起必然失败的 provider 查询并误报 failed。
				plan.SkipReason = "missing_dimension_" + strings.Join(missing, "_")
			}
		}
		if spec.Period > 0 {
			plan.Query.Period = fitEvidencePeriod(spec.Period, plan.Query.To-plan.Query.From)
		}
		plan.Query.Period = fitMetricPeriodForWindow(plan.Query.Period, plan.Query.From, plan.Query.To)
		plan.Query.Threshold = nil
		plan.Query.Operator = ""
		plans = append(plans, plan)
	}
	return plans, ""
}

func deriveResourceSaturationQueries(alert *AlertContext, specs []resourceSaturationMetricSpec, windows ...AnalysisWindow) ([]MetricEvidenceQuery, string) {
	plans, skip := deriveResourceSaturationQueryPlans(alert, specs, windows...)
	if skip != "" {
		return nil, skip
	}
	queries := make([]MetricEvidenceQuery, 0, len(plans))
	for _, plan := range plans {
		if plan.SkipReason != "" {
			continue
		}
		queries = append(queries, plan.Query)
	}
	return queries, ""
}

// collectResourceSaturation 采集伴随资源饱和证据（3.7b 通用化：
// 场景规格参数化——postgres RDS 伴随与 ECS 主机伴随同一执行机械）。
// 每个指标独立 finalize 并持久化快照；聚合结果只承载 status=ok 的序列，
// 失败/降权状态保留在 observations 中，避免“部分成功”被误当成整体失败。
func collectResourceSaturation(
	ctx context.Context,
	collector MetricEvidencePort,
	store EvidenceSnapshotStore,
	userID string,
	alert *AlertContext,
	specs []resourceSaturationMetricSpec,
	opts evidenceSnapshotOptions,
	windows ...AnalysisWindow,
) ([]ChatObservation, *MetricEvidenceResult) {
	plans, skip := deriveResourceSaturationQueryPlans(alert, specs, windows...)
	if skip != "" || collector == nil || len(plans) == 0 {
		return nil, nil
	}
	type outcome struct {
		query  MetricEvidenceQuery
		result *MetricEvidenceResult
	}
	outcomes := make([]outcome, len(plans))
	var wg sync.WaitGroup
	for i, plan := range plans {
		if plan.SkipReason != "" {
			continue
		}
		wg.Add(1)
		go func(index int, q MetricEvidenceQuery) {
			defer wg.Done()
			result, err := collector.Collect(ctx, userID, q)
			if err != nil {
				logger.From(ctx).Warn("postgres resource saturation evidence failed",
					logger.String("metric", q.Metric), logger.Error(err))
				result = &MetricEvidenceResult{Status: EvidenceStatusError, Reason: "evidence_collect_failed"}
			}
			if result != nil && result.Purpose == "" {
				result.Purpose = EvidencePurposeResourceSaturation
			}
			result = finalizeMetricEvidence(ctx, store, q, result, opts)
			outcomes[index] = outcome{query: q, result: result}
		}(i, plan.Query)
	}
	wg.Wait()

	observations := make([]ChatObservation, 0, len(plans))
	aggregate := &MetricEvidenceResult{
		Status:        EvidenceStatusOK,
		SchemaVersion: resourceSaturationViewSchemaVersion,
		Metrics:       []MetricEvidence{},
	}
	for index, plan := range plans {
		spec := plan.Spec
		query := plan.Query
		result := (*MetricEvidenceResult)(nil)
		if plan.SkipReason != "" {
			result = &MetricEvidenceResult{
				Status: EvidenceStatusSkipped, Reason: plan.SkipReason,
				ProjectID: query.ProjectID, ResourceID: query.ResourceID, CloudResourceID: query.CloudResourceID,
				WindowStart: query.From, WindowEnd: query.To, Period: query.Period, Aggregator: query.Aggregator,
			}
		} else {
			query = outcomes[index].query
			result = outcomes[index].result
		}
		obs := buildMetricEvidenceObservation(query, result)
		obs.Summary = resourceSaturationObservationSummary(spec, result)
		obs.Data["resource_saturation"] = true
		obs.Data["resource_aspect"] = spec.Aspect
		obs.Data["optional_evidence"] = true
		observations = append(observations, *obs)
		if result == nil || result.Status != EvidenceStatusOK || result.OriginalCount == 0 {
			// 查询成功但零数据点只是覆盖缺口，不能生成 first/peak/last 事实，
			// 也不应作为伴随资源瓶颈的支撑序列进入聚合视图。
			continue
		}
		mergeResourceSaturationResult(aggregate, result)
	}
	if len(aggregate.Metrics) == 0 {
		return observations, nil
	}
	// 聚合视图也只占一份模型输入预算；持久化快照仍保留逐指标定稿序列。
	// 超限时复用指标证据裁剪语义：先丢弃 points 保留统计，避免 4 个可选维度
	// 叠加后绕开 evidence_payload_max_bytes。
	capped, err := capMetricEvidenceBytes(aggregate, opts.MaxBytes)
	if err != nil {
		logger.From(ctx).Warn("postgres resource saturation aggregate encode failed", logger.Error(err))
		return observations, nil
	}
	if len(capped.Metrics) == 0 {
		return observations, nil
	}
	return observations, capped
}

func mergeResourceSaturationResult(aggregate, result *MetricEvidenceResult) {
	if aggregate.WindowStart == 0 {
		aggregate.WindowStart = result.WindowStart
		aggregate.WindowEnd = result.WindowEnd
		aggregate.CollectedAt = result.CollectedAt
		aggregate.Provider = result.Provider
		aggregate.ProjectID = result.ProjectID
		aggregate.ResourceID = result.ResourceID
		aggregate.CloudResourceID = result.CloudResourceID
		aggregate.Timezone = result.Timezone
		aggregate.Period = result.Period
		aggregate.Aggregator = result.Aggregator
	}
	// ECS 伴随/进程证据混合 SYS 300s 与 AGT 60s 粒度。聚合视图只有一个
	// period 字段；粒度不一致时继续保留首个值会把错误 granularity 暗示给模型。
	// 逐指标 observation/persisted snapshot 仍携带真实 period，聚合视图在混合时置零省略。
	if aggregate.Period != result.Period {
		aggregate.Period = 0
	}
	aggregate.Metrics = append(aggregate.Metrics, result.Metrics...)
	aggregate.OriginalCount += result.OriginalCount
	aggregate.RetainedCount += result.RetainedCount
	aggregate.Truncated = aggregate.Truncated || result.Truncated
}

func resourceSaturationObservationSummary(spec resourceSaturationMetricSpec, result *MetricEvidenceResult) string {
	status := EvidenceStatusError
	points := 0
	if result != nil {
		status = result.Status
		points = result.OriginalCount
	}
	if status == "" {
		status = EvidenceStatusOK
	}
	label := chatMetricDisplay(spec.Metric)
	if status == EvidenceStatusOK && points > 0 {
		return fmt.Sprintf("伴随资源证据 ok（%s，%d 点）", label, points)
	}
	if status == EvidenceStatusOK {
		return "伴随资源证据 ok（" + label + "，无数据点）"
	}
	return "伴随资源证据 " + status + "（" + label + "）"
}

// resourceSaturationCoverage 汇总场景可选维度的采集状态。profile 只有一行
// resource_saturation_metrics：全部可用为 ok，部分可用为 partial；查询成功但无数据、
// 维度不可定位跳过或规格未覆盖记 missing，采集/权限失败导致完全不可用才记 failed；
// collector 未运行仍为 optional_missing。partial/failed/missing 只用于透明度，不阻断分类。
func resourceSaturationCoverage(data *chatContextData) (string, string, string) {
	if data == nil {
		return EvidenceCoverageOptional, "", "resource saturation collector did not run"
	}
	// coverage 必须按当前告警所选场景的实际伴随规格计算；pglongtx 的四个维度
	// 只是无场景上下文时的兼容兜底，不能拿来评判 hostsat/rdsconn 的采集完整性。
	expectedSpecs := scenarioCompanionSpecs(data.Alert)
	if len(expectedSpecs) == 0 {
		expectedSpecs = postgresResourceSaturationMetrics
	}
	type aspectState struct {
		status string
		reason string
		points int
	}
	states := map[string]aspectState{}
	evidenceByAspect := map[string]string{}
	for _, obs := range data.Observations {
		if obs.Data == nil || obs.Data["resource_saturation"] != true {
			continue
		}
		aspect, _ := obs.Data["resource_aspect"].(string)
		if aspect == "" {
			aspect = resourceAspectOfMetric(obs.Data["metric"], expectedSpecs)
		}
		if aspect == "" {
			continue
		}
		states[aspect] = aspectState{status: obs.Status, reason: obs.Reason, points: chatObservationInt(obs.Data["point_count"])}
		if obs.Status == EvidenceStatusOK && strings.TrimSpace(obs.EvidenceID) != "" && evidenceByAspect[aspect] == "" {
			evidenceByAspect[aspect] = strings.TrimSpace(obs.EvidenceID)
		}
	}
	if len(states) == 0 {
		for _, obs := range data.Observations {
			isResourceObservation := obs.Data != nil && obs.Data["resource_saturation"] == true
			if obs.ToolCode != chatToolMetricsQuery || isResourceObservation {
				continue
			}
			if obs.Status == EvidenceStatusOK {
				continue
			}
			reason := strings.TrimSpace(obs.Reason)
			if reason == "" {
				reason = obs.Status
			}
			return EvidenceCoverageFailed, "", "metrics.query " + reason
		}
		return EvidenceCoverageOptional, "", "resource saturation collector did not run"
	}
	firstEvidence := ""
	problems := []string{}
	queryOKWithoutData := true
	sawCollectionFailure := false
	for _, spec := range expectedSpecs {
		state, seen := states[spec.Aspect]
		if !seen {
			queryOKWithoutData = false
			problems = append(problems, spec.Aspect+":not_collected")
			continue
		}
		if state.status != EvidenceStatusOK || state.points > 0 {
			queryOKWithoutData = false
		}
		if state.status != EvidenceStatusOK && state.status != EvidenceStatusSkipped {
			sawCollectionFailure = true
		}
		if state.status == EvidenceStatusOK && evidenceByAspect[spec.Aspect] != "" && state.points > 0 {
			if firstEvidence == "" {
				firstEvidence = evidenceByAspect[spec.Aspect]
			}
			continue
		}
		reason := strings.TrimSpace(state.reason)
		if reason == "" && state.status == EvidenceStatusOK {
			reason = "no_data_points"
		}
		if reason == "" {
			reason = state.status
		}
		if reason == "" {
			reason = "unavailable"
		}
		problems = append(problems, spec.Aspect+":"+reason)
	}
	if firstEvidence != "" {
		if len(problems) > 0 {
			return EvidenceCoveragePartial, firstEvidence, strings.Join(problems, "; ")
		}
		return EvidenceCoverageOK, firstEvidence, ""
	}
	if queryOKWithoutData || !sawCollectionFailure {
		return EvidenceCoverageMissing, "", strings.Join(problems, "; ")
	}
	return EvidenceCoverageFailed, "", strings.Join(problems, "; ")
}

func chatObservationInt(raw any) int {
	switch value := raw.(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	default:
		return 0
	}
}

func resourceAspectOfMetric(raw any, specs []resourceSaturationMetricSpec) string {
	metric, _ := raw.(string)
	for _, spec := range specs {
		if strings.EqualFold(strings.TrimSpace(metric), spec.Metric) {
			return spec.Aspect
		}
	}
	return ""
}

// resourceSaturationStatusEntries 是给 analyze payload/coverage 使用的轻量采集状态，
// 不携带 points，避免把伴随证据重复塞进模型输入。
func resourceSaturationStatusEntries(observations []ChatObservation) []map[string]any {
	out := make([]map[string]any, 0, len(observations))
	for _, obs := range observations {
		if obs.Data == nil || obs.Data["resource_saturation"] != true {
			continue
		}
		entry := map[string]any{
			"aspect":      obs.Data["resource_aspect"],
			"metric":      obs.Data["metric"],
			"status":      obs.Status,
			"point_count": chatObservationInt(obs.Data["point_count"]),
		}
		if strings.TrimSpace(obs.Reason) != "" {
			entry["reason"] = obs.Reason
		}
		if strings.TrimSpace(obs.EvidenceID) != "" {
			entry["evidence_id"] = obs.EvidenceID
		}
		out = append(out, entry)
	}
	return out
}
