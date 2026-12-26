package application

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/734965549/aiops/internal/ai/domain"
)

type chatMetricParams struct {
	AccountID  string            `json:"account_id"`
	Region     string            `json:"region"`
	ProjectID  string            `json:"project_id"`
	Namespace  string            `json:"namespace"`
	Metric     string            `json:"metric"`
	ResourceID string            `json:"resource_id"`
	Dimensions map[string]string `json:"dimensions"`
	From       *int64            `json:"from"`
	To         *int64            `json:"to"`
	Period     int               `json:"period"`
	Aggregator string            `json:"aggregator"`
}

// buildMetricEvidenceQuery 合并模型参数与推导上下文，并执行 §10.12.1 的边界校验。
// 未传 resource_id 时优先级：模型显式参数 > 告警推导 > 当前页面资源上下文。
// 传了 resource_id 时：account_id/region/project_id/namespace/dimensions 只能来自该资源或模型显式参数，
// 禁止用告警或当前页面资源补齐；缺失返回 skipped 与具体原因。时间未显式提供且存在告警时使用告警时段。
// explicitResource 必须是经 AssetReader.GetForAnalysis 校验数据范围后的资源；nil 表示未传 resource_id。
// 返回 status 非空表示不应发起取数：skipped（上下文缺失）或 invalid_argument（参数非法）。
func buildMetricEvidenceQuery(alert *AlertContext, resource, explicitResource *AssetContext, raw map[string]any, now int64) (MetricEvidenceQuery, string, string) {
	return buildMetricEvidenceQueryWithWindow(alert, resource, explicitResource, raw, now, AnalysisWindow{})
}

// buildMetricEvidenceQueryWithWindow 在统一分析窗口基础上合并模型参数与推导上下文。
// 模型显式 from/to 优先于统一窗口；未显式提供时一律使用统一窗口（已按问题/页面/时长/告警/默认值解析）。
func buildMetricEvidenceQueryWithWindow(alert *AlertContext, resource, explicitResource *AssetContext, raw map[string]any, now int64, window AnalysisWindow) (MetricEvidenceQuery, string, string) {
	alertQuery, alertSkip := MetricEvidenceQuery{}, "no_alert"
	if alert != nil {
		alertQuery, alertSkip = deriveMetricEvidenceQuery(alert)
	}
	if !window.Valid() {
		nowTime := time.Unix(now, 0)
		if now <= 0 {
			nowTime = time.Now()
		}
		window = resolveAnalysisWindowFor(domain.SessionContext{}, "", alert, nowTime, "")
	}

	params := chatMetricParams{}
	hasParams, err := decodeToolParams(raw, &params)
	if err != nil {
		return MetricEvidenceQuery{}, chatObservationStatusInvalidArgument, "invalid metrics.query params"
	}
	params.AccountID = strings.TrimSpace(params.AccountID)
	params.Region = strings.TrimSpace(params.Region)
	params.ProjectID = strings.TrimSpace(params.ProjectID)
	params.Namespace = strings.TrimSpace(params.Namespace)
	params.Metric = strings.TrimSpace(params.Metric)
	params.ResourceID = strings.TrimSpace(params.ResourceID)
	params.Aggregator = strings.TrimSpace(params.Aggregator)
	if params.ResourceID != "" && explicitResource == nil {
		return MetricEvidenceQuery{}, chatObservationStatusInvalidArgument, "resource_id could not be resolved"
	}
	if (params.From == nil) != (params.To == nil) {
		return MetricEvidenceQuery{}, chatObservationStatusInvalidArgument, "from and to must be provided together"
	}

	query := MetricEvidenceQuery{}
	if explicitResource != nil {
		identity := deriveMetricResourceIdentity(explicitResource)
		if len(params.Dimensions) > 0 && len(identity.Dimensions) > 0 &&
			!sameMetricDimensions(params.Dimensions, identity.Dimensions) {
			return MetricEvidenceQuery{}, chatObservationStatusInvalidArgument, "resource_id and dimensions refer to different resources"
		}
		query = identity
		if alertQuery.Metric != "" {
			query.Metric = alertQuery.Metric
		}
		query.Period = chatMetricDefaultPeriod
		query.Aggregator = "average"
		if alertQuery.Period > 0 {
			query.Period = alertQuery.Period
		}
		if alertQuery.Aggregator != "" {
			query.Aggregator = alertQuery.Aggregator
		}
		query.From, query.To = window.From, window.To
	} else {
		resourceQuery, resourceSkip := deriveResourceMetricQuery(resource)
		if !hasParams && alertSkip != "" && resourceSkip != "" {
			reason := "no_alert"
			if alert != nil {
				reason = alertSkip
			} else if resource != nil {
				reason = resourceSkip
			}
			return MetricEvidenceQuery{}, "skipped", reason
		}
		mergeMetricQueryFields(&query, resourceQuery)
		mergeMetricQueryFields(&query, alertQuery)
		if len(alertQuery.Dimensions) > 0 {
			query.ResourceID = alertQuery.ResourceID
			query.CloudResourceID = alertQuery.CloudResourceID
		} else {
			query.ResourceID = resourceQuery.ResourceID
			query.CloudResourceID = resourceQuery.CloudResourceID
		}
	}
	if params.AccountID != "" {
		query.AccountID = params.AccountID
	}
	if params.Region != "" {
		query.Region = params.Region
	}
	if params.ProjectID != "" {
		query.ProjectID = params.ProjectID
	}
	if params.Namespace != "" {
		query.Namespace = params.Namespace
	}
	if params.Metric != "" {
		query.Metric = params.Metric
	}
	if len(params.Dimensions) > 0 {
		query.Dimensions = params.Dimensions
	}
	if params.AccountID != "" || params.Region != "" || params.ProjectID != "" || len(params.Dimensions) > 0 {
		query.ResourceID = ""
		query.CloudResourceID = ""
	}
	if params.Aggregator != "" {
		query.Aggregator = params.Aggregator
	}
	if params.Period != 0 {
		query.Period = params.Period
	}
	if params.From != nil && params.To != nil {
		query.From, query.To = *params.From, *params.To
	} else {
		// 未显式提供 from/to 时统一使用分析窗口，不再按告警/资源各算各的。
		query.From, query.To = window.From, window.To
	}
	if params.Period == 0 {
		query.Period = fitMetricPeriodForWindow(query.Period, query.From, query.To)
	} else {
		query.Period = params.Period
	}
	query.Metric = normalizeRDSMetricAlias(query.Namespace, query.Metric)

	query.AccountID = strings.TrimSpace(query.AccountID)
	query.Region = strings.TrimSpace(query.Region)
	query.ProjectID = strings.TrimSpace(query.ProjectID)
	query.Namespace = strings.TrimSpace(query.Namespace)
	query.Metric = strings.TrimSpace(query.Metric)
	query.Aggregator = strings.TrimSpace(query.Aggregator)
	switch {
	case query.AccountID == "":
		return MetricEvidenceQuery{}, "skipped", "no_account"
	case query.Region == "":
		return MetricEvidenceQuery{}, "skipped", "no_region"
	case query.Namespace == "":
		return MetricEvidenceQuery{}, "skipped", "no_namespace"
	case query.Metric == "":
		return MetricEvidenceQuery{}, "skipped", "no_metric"
	case len(query.Dimensions) == 0:
		return MetricEvidenceQuery{}, "skipped", "no_dimensions"
	}
	if reason := validateMetricToolQuery(query); reason != "" {
		return MetricEvidenceQuery{}, chatObservationStatusInvalidArgument, reason
	}

	// 阈值只在指标与告警推导指标一致时继承，避免模型换指标后仍套用旧阈值。
	if alertQuery.Metric != "" && strings.EqualFold(query.Metric, alertQuery.Metric) {
		query.Threshold = alertQuery.Threshold
		query.Operator = alertQuery.Operator
	} else {
		query.Threshold = nil
		query.Operator = ""
	}
	return query, "", ""
}

// deriveMetricResourceIdentity 从 resource_id 对应资源推导指标查询身份字段。
// 缺失字段保持为空，由最终校验返回 skipped 原因；该路径禁止用告警或当前页面资源补齐。
func deriveMetricResourceIdentity(resource *AssetContext) MetricEvidenceQuery {
	query := MetricEvidenceQuery{}
	if resource == nil {
		return query
	}
	query.ResourceID = strings.TrimSpace(resource.ResourceID)
	query.CloudResourceID = strings.TrimSpace(resource.CloudResourceID)
	query.AccountID = strings.TrimSpace(resource.AccountID)
	query.Region = strings.TrimSpace(resource.Region)
	if resource.Labels != nil {
		query.ProjectID = strings.TrimSpace(resource.Labels["project_id"])
	}
	selector := deriveResourceCloudSelector(resource)
	query.Namespace = selector.Namespace
	if selector.DimensionName != "" && selector.DimensionValue != "" {
		query.Dimensions = map[string]string{selector.DimensionName: selector.DimensionValue}
	}
	return query
}

// mergeMetricQueryFields 把 src 的非空推导字段覆盖到 dst；用于资源上下文（低）与告警（中）的逐层回退。
func mergeMetricQueryFields(dst *MetricEvidenceQuery, src MetricEvidenceQuery) {
	if dst == nil {
		return
	}
	if src.AccountID != "" {
		dst.AccountID = src.AccountID
	}
	if src.Region != "" {
		dst.Region = src.Region
	}
	if src.ProjectID != "" {
		dst.ProjectID = src.ProjectID
	}
	if src.Namespace != "" {
		dst.Namespace = src.Namespace
	}
	if src.Metric != "" {
		dst.Metric = src.Metric
	}
	if len(src.Dimensions) > 0 {
		dst.Dimensions = src.Dimensions
	}
	if src.From > 0 {
		dst.From = src.From
	}
	if src.To > 0 {
		dst.To = src.To
	}
	if src.Period > 0 {
		dst.Period = src.Period
	}
	if src.Aggregator != "" {
		dst.Aggregator = src.Aggregator
	}
	if src.Threshold != nil {
		dst.Threshold = src.Threshold
	}
	if src.Operator != "" {
		dst.Operator = src.Operator
	}
	if src.ResourceID != "" {
		dst.ResourceID = src.ResourceID
	}
	if src.CloudResourceID != "" {
		dst.CloudResourceID = src.CloudResourceID
	}
}

// sameMetricDimensions 判定模型显式 dimensions 与 resource_id 推导维度是否指向同一对象。
func sameMetricDimensions(a, b map[string]string) bool {
	normA := normalizeMetricDimensions(a)
	normB := normalizeMetricDimensions(b)
	if len(normA) != len(normB) {
		return false
	}
	for key, value := range normA {
		if normB[key] != value {
			return false
		}
	}
	return true
}

func normalizeMetricDimensions(dims map[string]string) map[string]string {
	out := make(map[string]string, len(dims))
	for key, value := range dims {
		out[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return out
}

func validateMetricToolQuery(q MetricEvidenceQuery) string {
	if q.From <= 0 || q.To <= 0 || q.From >= q.To {
		return "invalid time range"
	}
	if utf8.RuneCountInString(q.AccountID) > chatMetricMaxIdentityRunes ||
		utf8.RuneCountInString(q.Region) > chatMetricMaxIdentityRunes ||
		utf8.RuneCountInString(q.ProjectID) > chatMetricMaxIdentityRunes ||
		utf8.RuneCountInString(q.Metric) > chatMetricMaxIdentityRunes {
		return "metric identity fields are too long"
	}
	if !chatNamespacePattern.MatchString(strings.TrimSpace(q.Namespace)) {
		return "invalid namespace"
	}
	period := q.Period
	if period < 0 {
		return "period below minimum 10 seconds"
	}
	if period == 0 {
		period = chatMetricDefaultPeriod
	}
	if period < chatMetricMinPeriod {
		return "period below minimum 10 seconds"
	}
	window := q.To - q.From
	if window > chatMetricMaxWindowSec {
		if period < chatMetricLongWindowMinPeriodSec {
			return "time range exceeds 7 days; period must be at least 3600"
		}
		if window > chatMetricMaxLongWindowSec {
			return "time range exceeds maximum 30 days"
		}
	}
	if window/int64(period)+1 > chatMetricMaxPoints {
		return "too many data points"
	}
	if len(q.Dimensions) > chatMetricMaxDimensions {
		return "too many dimensions"
	}
	for key, value := range q.Dimensions {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || value == "" {
			return "dimensions contain empty key or value"
		}
		if utf8.RuneCountInString(key) > chatMetricMaxDimensionKeyRunes ||
			utf8.RuneCountInString(value) > chatMetricMaxDimensionValueRunes {
			return "dimension key or value is too long"
		}
	}
	return ""
}
