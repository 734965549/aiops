package application

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	maxEvidencePayloadBytes = 32 * 1024
	defaultEvidencePeriod   = 300
	evidenceWindowBefore    = 30 * 60
	evidenceWindowAfter     = 10 * 60
	evidenceMinWindow       = 60 * 60
	// evidenceMaxWindow 略小于 QueryService 的 7 天上限；长告警优先保留最近证据，避免必然降级。
	evidenceMaxWindow = 6*24*60*60 + 12*60*60
)

// metricEvidenceMetaLabels 是告警定位元数据，不是 CES 指标维度，取数时必须剔除。
var metricEvidenceMetaLabels = map[string]struct{}{
	"account_id":        {},
	"region":            {},
	"project_id":        {},
	"record_id":         {},
	"alarm_id":          {},
	"rule_name":         {},
	"metric_name":       {},
	"ces_metric_name":   {},
	"resource_type":     {},
	"ces_namespace":     {},
	"cloud_resource_id": {},
}

// chatResourceNamespaceByType 对齐 observability 侧 CES namespace 映射；
// AI 侧保留独立表，避免依赖 provider 实现（ops/ai-contract.md §10.12.1）。
var chatResourceNamespaceByType = map[string]string{
	"ecs":       "SYS.ECS",
	"evs":       "SYS.EVS",
	"vpc":       "SYS.VPC",
	"eip":       "SYS.VPC",
	"bandwidth": "SYS.VPC",
	"subnet":    "SYS.VPC",
	"peering":   "SYS.VPC",
	"elb":       "SYS.ELB",
	"rds":       "SYS.RDS",
	"obs":       "SYS.OBS",
	"dcs":       "SYS.DCS",
	"dms":       "SYS.DMS",
	"cce":       "SYS.CCE",
	"cbr":       "SYS.CBR",
	"vpcep":     "SYS.VPCEP",
	"nat":       "SYS.NAT",
	"sfs":       "SYS.SFS",
	"apm":       "SYS.APM",
	"ces":       "SYS.CES",
}

// chatResourceDimensionByType 是各云资源类型的 CES 主维度名，与资产同步的优选维度一致。
var chatResourceDimensionByType = map[string]string{
	"ecs":       "instance_id",
	"evs":       "disk_name",
	"eip":       "publicip_id",
	"bandwidth": "bandwidth_id",
	"subnet":    "subnet_id",
	"peering":   "peering_id",
	"vpc":       "vpc_id",
	"elb":       "loadbalancer_id",
	"rds":       "rds_cluster_id",
	"obs":       "bucket_name",
	"dcs":       "dcs_instance_id",
	"dms":       "dms_instance_id",
	"cce":       "cluster_id",
	"cbr":       "instance_id",
	"vpcep":     "vpcep_id",
	"nat":       "nat_gateway_id",
	"sfs":       "share_id",
}

// chatResourceDimensionByNamespace 在云资源类型缺失时按 namespace 兜底主维度。
var chatResourceDimensionByNamespace = map[string]string{
	"SYS.ECS":               "instance_id",
	"SYS.EVS":               "disk_name",
	"SYS.VPC":               "publicip_id",
	"SYS.ELB":               "loadbalancer_id",
	"SYS.RDS":               "rds_cluster_id",
	"SYS.RDS_MYSQL_CLUSTER": "rds_cluster_id",
	"SYS.OBS":               "bucket_name",
	"SYS.DCS":               "dcs_instance_id",
	"SYS.DMS":               "dms_instance_id",
	"SYS.CCE":               "cluster_id",
	"SYS.CBR":               "instance_id",
	"SYS.VPCEP":             "vpcep_id",
	"SYS.NAT":               "nat_gateway_id",
	"SYS.SFS":               "share_id",
}

type resourceCloudSelector struct {
	Namespace      string
	DimensionName  string
	DimensionValue string
}

func containsDimension(dims []string, want string) bool {
	for _, dim := range dims {
		if strings.EqualFold(dim, want) {
			return true
		}
	}
	return false
}

// deriveResourceCloudSelector 从资产标签与云资源类型推导 CES namespace 与主维度。
// namespace：labels.namespace > 云类型映射。
// 维度名：云类型映射命中 labels.dim_name（云同步实际维度）时优先，否则取实际维度首项，
// 再回退云类型映射与 namespace 映射（RDS 单机/集群、VPC 子类型维度不同，以实际维度为准）。
// 维度值：labels[主维度] > labels.instance_id > cloud_resource_id（云同步写入的稳定 ID）。
func deriveResourceCloudSelector(resource *AssetContext) resourceCloudSelector {
	if resource == nil {
		return resourceCloudSelector{}
	}
	labels := resource.Labels
	cloudType := strings.ToLower(strings.TrimSpace(resource.CloudResourceType))
	namespace := strings.TrimSpace(labels["namespace"])
	if namespace == "" {
		namespace = chatResourceNamespaceByType[cloudType]
	}
	actualDims := make([]string, 0, 2)
	for _, item := range strings.Split(labels["dim_name"], ",") {
		if name := strings.TrimSpace(item); name != "" {
			actualDims = append(actualDims, name)
		}
	}
	dimensionName := ""
	if typeDim := chatResourceDimensionByType[cloudType]; typeDim != "" && containsDimension(actualDims, typeDim) {
		dimensionName = typeDim
	}
	if dimensionName == "" && len(actualDims) > 0 {
		dimensionName = actualDims[0]
	}
	if dimensionName == "" {
		dimensionName = chatResourceDimensionByType[cloudType]
	}
	if dimensionName == "" {
		dimensionName = chatResourceDimensionByNamespace[namespace]
	}
	dimensionValue := ""
	if dimensionName != "" {
		dimensionValue = strings.TrimSpace(labels[dimensionName])
	}
	if dimensionValue == "" {
		dimensionValue = strings.TrimSpace(labels["instance_id"])
	}
	if dimensionValue == "" {
		dimensionValue = strings.TrimSpace(resource.CloudResourceID)
	}
	return resourceCloudSelector{
		Namespace: namespace, DimensionName: dimensionName, DimensionValue: dimensionValue,
	}
}

// deriveResourceMetricQuery 从资源上下文推导指标取数请求（指标名不可推导，留给模型指定）。
// 返回非空 skip 原因表示关键维度缺失；query 中仍保留已推导字段供模型参数回填。
func deriveResourceMetricQuery(resource *AssetContext) (MetricEvidenceQuery, string) {
	query := MetricEvidenceQuery{Period: defaultEvidencePeriod, Aggregator: "average"}
	if resource == nil {
		return query, "no_resource"
	}
	query.ResourceID = strings.TrimSpace(resource.ResourceID)
	query.CloudResourceID = strings.TrimSpace(resource.CloudResourceID)
	query.AccountID = strings.TrimSpace(resource.AccountID)
	if query.AccountID == "" {
		return query, "no_account"
	}
	query.Region = strings.TrimSpace(resource.Region)
	if query.Region == "" {
		return query, "no_region"
	}
	selector := deriveResourceCloudSelector(resource)
	query.Namespace = selector.Namespace
	if query.Namespace == "" {
		return query, "no_namespace"
	}
	if selector.DimensionName != "" && selector.DimensionValue != "" {
		query.Dimensions = map[string]string{selector.DimensionName: selector.DimensionValue}
	}
	if len(query.Dimensions) == 0 {
		return query, "no_dimensions"
	}
	now := time.Now().Unix()
	query.From, query.To = now-evidenceMinWindow, now
	return query, ""
}

// deriveMetricEvidenceQuery 从告警快照推导只读指标取数请求。
// 返回非空 skip 原因表示证据不可取，调用方应注入 skipped 状态而不是发起查询。
func deriveMetricEvidenceQuery(alert *AlertContext) (MetricEvidenceQuery, string) {
	if alert == nil {
		return MetricEvidenceQuery{}, "no_alert"
	}
	labels := alert.Labels
	if labels == nil {
		labels = map[string]string{}
	}
	accountID := strings.TrimSpace(labels["account_id"])
	if accountID == "" {
		return MetricEvidenceQuery{}, "no_account"
	}
	region := strings.TrimSpace(labels["region"])
	if region == "" {
		return MetricEvidenceQuery{}, "no_region"
	}
	projectID := strings.TrimSpace(labels["project_id"])
	namespace := strings.TrimSpace(labels["ces_namespace"])
	if namespace == "" {
		namespace = evidenceAnnotationString(alert.Annotations, "ces_namespace")
	}
	if namespace == "" {
		return MetricEvidenceQuery{}, "no_namespace"
	}
	metric := strings.TrimSpace(labels["metric_name"])
	if metric == "" {
		metric = strings.TrimSpace(labels["ces_metric_name"])
	}
	if metric == "" {
		metric = evidenceAnnotationString(alert.Annotations, "ces_metric_name")
	}
	if metric == "" {
		return MetricEvidenceQuery{}, "no_metric"
	}
	namespace, metric = normalizeECSMetricIdentity(namespace, metric)
	dimensions := evidenceDimensions(labels)
	if len(dimensions) == 0 {
		return MetricEvidenceQuery{}, "no_dimensions"
	}
	from, to := evidenceTimeWindow(alert)
	return MetricEvidenceQuery{
		AccountID:  accountID,
		Region:     region,
		ProjectID:  projectID,
		Namespace:  namespace,
		Metric:     metric,
		Dimensions: dimensions,
		ResourceID: strings.TrimSpace(alert.ResourceID), CloudResourceID: strings.TrimSpace(labels["cloud_resource_id"]),
		From:       from,
		To:         to,
		Period:     evidenceQueryPeriod(alert.Annotations, to-from, namespace),
		Aggregator: evidenceAggregator(evidenceAnnotationString(alert.Annotations, "ces_filter")),
		Threshold:  evidenceThreshold(alert.Annotations),
		Operator:   evidenceAnnotationString(alert.Annotations, "ces_operator"),
	}, ""
}

func evidenceDimensions(labels map[string]string) map[string]string {
	out := make(map[string]string, len(labels))
	for key, value := range labels {
		name := strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if name == "" || value == "" {
			continue
		}
		if _, meta := metricEvidenceMetaLabels[name]; meta {
			continue
		}
		out[name] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func evidenceTimeWindow(alert *AlertContext) (int64, int64) {
	now := time.Now().Unix()
	from := now - evidenceMinWindow
	if alert.FirstSeenAt > 0 {
		from = alert.FirstSeenAt - evidenceWindowBefore
	}
	to := now
	if alert.LastSeenAt > 0 {
		to = alert.LastSeenAt + evidenceWindowAfter
	}
	if to <= from {
		to = from + evidenceMinWindow
	}
	if to > now {
		to = now
	}
	if from >= to {
		from = to - evidenceMinWindow
	}
	if to-from > evidenceMaxWindow {
		from = to - evidenceMaxWindow
	}
	if from < 0 {
		from = 0
	}
	return from, to
}

func evidenceAggregator(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "max":
		return "max"
	case "min":
		return "min"
	case "sum":
		return "sum"
	case "variance", "var":
		return "variance"
	default:
		return "average"
	}
}

func evidenceThreshold(annotations map[string]any) *float64 {
	raw := evidenceAnnotationString(annotations, "ces_threshold")
	if raw == "" {
		return nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return nil
	}
	return &value
}

func evidenceAnnotationString(annotations map[string]any, key string) string {
	if annotations == nil {
		return ""
	}
	value, ok := annotations[key]
	if !ok || value == nil {
		return ""
	}
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case fmt.Stringer:
		return strings.TrimSpace(v.String())
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

// metricEvidencePointCount 汇总所有指标序列的数据点数（裁剪前统计）。
func metricEvidencePointCount(evidence *MetricEvidenceResult) int {
	if evidence == nil {
		return 0
	}
	total := 0
	for _, metric := range evidence.Metrics {
		total += len(metric.Points)
	}
	return total
}

// chatMetricPromptMaxPoints 限制进 Prompt 的每序列数据点数：全量点会使 Prompt
// 随轮次膨胀、模型调用耗时线性上涨；峰值时刻与破限片段统计已在降采样前基于全量序列
// 计算（annotateMetricEvidenceDerivedStats），点集用于呈现趋势形状。
const chatMetricPromptMaxPoints = 288

// EvidenceLocation 解析证据统计时区；空值或非法值回退 UTC，保证 timezone 标注与实际统计一致。
func EvidenceLocation(timezone string) *time.Location {
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC
	}
	return loc
}

// EvidenceLocalTime 将 Unix 秒按证据时区格式化为 "2006-01-02 15:04"。
func EvidenceLocalTime(ts int64, loc *time.Location) string {
	if ts <= 0 {
		return ""
	}
	if loc == nil {
		loc = time.UTC
	}
	return time.Unix(ts, 0).In(loc).Format("2006-01-02 15:04")
}

// EvidenceBreachTopHours 汇总越限点最多的小时（最多 3 个），供模型直接识别周期性时段。
func EvidenceBreachTopHours(byHour []int) string {
	total := 0
	type hourCount struct{ hour, count int }
	counts := make([]hourCount, 0, 24)
	for hour, count := range byHour {
		if count <= 0 {
			continue
		}
		total += count
		counts = append(counts, hourCount{hour: hour, count: count})
	}
	if total == 0 {
		return ""
	}
	sort.Slice(counts, func(i, j int) bool {
		if counts[i].count != counts[j].count {
			return counts[i].count > counts[j].count
		}
		return counts[i].hour < counts[j].hour
	})
	if len(counts) > 3 {
		counts = counts[:3]
	}
	parts := make([]string, 0, len(counts))
	for _, item := range counts {
		parts = append(parts, fmt.Sprintf("%02d:00-%02d:59=%d(%.1f%%)",
			item.hour, item.hour, item.count, float64(item.count)*100/float64(total)))
	}
	return strings.Join(parts, "; ")
}

// annotateMetricEvidenceDerivedStats 在降采样前补充峰值时刻与越限片段统计，
// 避免点数裁剪后模型无法回答"峰值出现在何时、越限持续多久、是否频繁抖动"。
// BreachWindows 作为紧凑片段摘要随快照持久化，供 PostgreSQL 会话轮次与后续回放使用；
// 这样交互链路即使把 points 降采样到 prompt 上限，也不会丢掉孤立短时破限片段。
func annotateMetricEvidenceDerivedStats(evidence *MetricEvidenceResult, q MetricEvidenceQuery, loc *time.Location) {
	if evidence == nil {
		return
	}
	if loc == nil {
		loc = time.UTC
	}
	period := q.Period
	if period <= 0 {
		period = evidence.Period
	}
	gapPeriod := period
	if gapPeriod <= 0 {
		gapPeriod = defaultEvidencePeriod
	}
	gapTolerance := int64(gapPeriod) * 2
	for i := range evidence.Metrics {
		metric := &evidence.Metrics[i]
		if len(metric.Points) == 0 {
			continue
		}
		points := append([][2]float64(nil), metric.Points...)
		sort.SliceStable(points, func(i, j int) bool { return points[i][0] < points[j][0] })
		peakIndex := 0
		for j := 1; j < len(points); j++ {
			if points[j][1] > points[peakIndex][1] {
				peakIndex = j
			}
		}
		peakAt := int64(points[peakIndex][0])
		metric.PeakAt = &peakAt
		metric.PeakAtLocal = EvidenceLocalTime(peakAt, loc)
		if q.Threshold == nil || strings.TrimSpace(q.Operator) == "" {
			continue
		}
		episodes, current, longest, breachCount := 0, 0, 0, 0
		inBreach := false
		breachByHour := make([]int, 24)
		breachDays := make(map[string]struct{})
		breachWindows := []MetricEvidenceBreachWindow{}
		var breachFirstAt, episodeStart, lastBreach int64
		closeBreach := func() {
			if !inBreach {
				return
			}
			breachWindows = append(breachWindows, MetricEvidenceBreachWindow{Start: episodeStart, End: lastBreach})
			inBreach = false
			current = 0
		}
		for _, point := range points {
			ts := int64(point[0])
			if isBreachValue(q.Operator, point[1], *q.Threshold) {
				breachCount++
				if inBreach && ts-lastBreach > gapTolerance {
					// 中间没有数据点超过两个 period 时不能把它们当作连续越限；
					// 非越限点则更直接，立即关闭当前片段。
					closeBreach()
				}
				if !inBreach {
					episodes++
					inBreach = true
					episodeStart = ts
					current = 0
				}
				current++
				if current > longest {
					longest = current
				}
				lastBreach = ts
				local := time.Unix(ts, 0).In(loc)
				breachByHour[local.Hour()]++
				breachDays[local.Format("2006-01-02")] = struct{}{}
				if breachCount == 1 || ts < breachFirstAt {
					breachFirstAt = ts
				}
			} else {
				closeBreach()
			}
		}
		closeBreach()
		metric.BreachWindows = breachWindows
		metric.BreachPoints = breachCount
		metric.BreachEpisodes = episodes
		if period > 0 {
			metric.BreachDurationSeconds = int64(breachCount) * int64(period)
			metric.LongestBreachSeconds = int64(longest) * int64(period)
		}
		if breachCount > 0 {
			metric.BreachByHour = breachByHour
			metric.BreachTopHours = EvidenceBreachTopHours(breachByHour)
			metric.BreachDays = len(breachDays)
			metric.BreachFirstAt = &breachFirstAt
			metric.BreachFirstAtLocal = EvidenceLocalTime(breachFirstAt, loc)
		}
	}
}

func isBreachValue(operator string, value, threshold float64) bool {
	switch strings.TrimSpace(operator) {
	case ">":
		return value > threshold
	case ">=":
		return value >= threshold
	case "<":
		return value < threshold
	case "<=":
		return value <= threshold
	case "=", "==":
		return value == threshold
	case "!=":
		return value != threshold
	default:
		return false
	}
}

// downsampleMetricsForPrompt 返回 points 降采样后的序列副本，供观测携带进 Prompt。
// maxPoints 由调用方（快照选项）传入，缺省回落到对话路径上限。
func downsampleMetricsForPrompt(metrics []MetricEvidence, maxPoints int) []MetricEvidence {
	if maxPoints <= 0 {
		maxPoints = chatMetricPromptMaxPoints
	}
	out := make([]MetricEvidence, len(metrics))
	for i, m := range metrics {
		m.Points = strideSamplePoints(m.Points, maxPoints)
		out[i] = m
	}
	return out
}

// strideSamplePoints 等步长采样（含首末点），len<=max 时原样返回。
func strideSamplePoints(points [][2]float64, max int) [][2]float64 {
	if max <= 1 || len(points) <= max {
		return points
	}
	out := make([][2]float64, 0, max)
	step := float64(len(points)-1) / float64(max-1)
	for i := 0; i < max; i++ {
		out = append(out, points[int(float64(i)*step+0.5)])
	}
	return out
}

func evidenceIDs(evidence *MetricEvidenceResult) []string {
	if evidence == nil {
		return nil
	}
	seen := make(map[string]struct{}, len(evidence.Metrics)+1)
	ids := make([]string, 0, len(evidence.Metrics)+1)
	appendID := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	appendID(evidence.EvidenceID)
	for _, metric := range evidence.Metrics {
		appendID(metric.EvidenceID)
	}
	return ids
}

func filterAnalyzeEvidenceReferences(references []string, evidences ...*MetricEvidenceResult) []string {
	supported := map[string]struct{}{}
	failed := map[string]struct{}{}
	for _, evidence := range evidences {
		if evidence == nil {
			continue
		}
		for _, id := range evidenceIDs(evidence) {
			if evidence.Status == EvidenceStatusOK {
				supported[id] = struct{}{}
			} else {
				failed[id] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(references))
	for _, reference := range references {
		reference = strings.TrimSpace(reference)
		blocked := false
		for id := range failed {
			if id != "" && strings.Contains(reference, id) {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}
		if strings.HasPrefix(reference, "observability evidence ") {
			id := strings.TrimSpace(strings.TrimPrefix(reference, "observability evidence "))
			if _, ok := supported[id]; !ok {
				continue
			}
		}
		if reference != "" {
			out = append(out, reference)
		}
	}
	return out
}

func evidenceReferences(evidences ...*MetricEvidenceResult) []string {
	ids := []string{}
	seen := map[string]struct{}{}
	for _, evidence := range evidences {
		if evidence == nil || evidence.Status != EvidenceStatusOK {
			continue
		}
		for _, id := range evidenceIDs(evidence) {
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, "observability evidence "+id)
	}
	return out
}
