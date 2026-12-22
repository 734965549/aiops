package elb

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// Classify 做保守的确定性分类：只确认 ELB 告警状态本身（健康检查异常/恢复、
// 后端异常数量、资源指标越限），不臆断后端进程、网络、配置或流量驱动因。
func (s *Scenario) Classify(_ []engine.Fact, items []engine.Evidence) *engine.RootCause {
	series, evidenceID := primarySeries(items)
	if series == nil {
		return nil
	}
	metric := strings.ToLower(strings.TrimSpace(series.Metric))
	switch metric {
	case "healthcheckunhealthy":
		return &engine.RootCause{
			Code:        "elb_backend_health_abnormal",
			Confidence:  "high",
			Summary:     "ELB 健康检查异常告警已确认触发（healthCheckUnhealthy）；该指标为事件型健康检查指标，异常后端数量与具体驱动因（后端 ECS 进程、端口监听、安全组/网络、健康检查配置或节点故障）仍需后端证据确认",
			EvidenceIDs: []string{evidenceID},
		}
	case "healthcheckrecovery":
		return &engine.RootCause{
			Code:        "elb_backend_health_recovered",
			Confidence:  "high",
			Summary:     "ELB 健康检查恢复正常告警已确认触发（healthCheckRecovery）；恢复事件表示此前异常后端恢复健康，不代表根因已查明，仍需复盘异常时段的日志、trace、变更与后端状态",
			EvidenceIDs: []string{evidenceID},
		}
	case "m9_abnormal_servers":
		hit, direction := ruleConditionHit(series)
		if !hit || direction != "high" {
			return nil
		}
		return &engine.RootCause{
			Code:        "elb_backend_health_abnormal",
			Confidence:  "high",
			Summary:     abnormalBackendSummary(series),
			EvidenceIDs: []string{evidenceID},
		}
	case "ma_normal_servers":
		hit, _ := ruleConditionHit(series)
		if !hit || !isLowWatermarkOperator(series.Operator) {
			return nil
		}
		return &engine.RootCause{
			Code:        "elb_backend_health_abnormal",
			Confidence:  "high",
			Summary:     noHealthyBackendSummary(series),
			EvidenceIDs: []string{evidenceID},
		}
	}
	code := usageRootCauseCode(metric)
	if code == "" {
		return nil
	}
	if !isHighWatermarkOperator(series.Operator) || series.Threshold == nil || series.Peak == nil || !highWatermarkBreached(series) {
		return nil
	}
	summary := fmt.Sprintf("ELB 指标 %s 峰值 %g%s %s阈值 %g%s；已确认负载均衡资源指标越限，业务流量突增、容量不足、攻击或后端处理变慢等驱动因仍需日志、trace、拓扑与变更证据确认",
		series.Metric, *series.Peak, displayUnit(series.Unit), highThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit))
	return &engine.RootCause{
		Code:        code,
		Confidence:  "high",
		Summary:     summary,
		EvidenceIDs: []string{evidenceID},
	}
}

func abnormalBackendSummary(series *evidence.MetricEvidence) string {
	statement := "已确认 ELB 存在异常后端服务器"
	if series.Peak != nil && series.Threshold != nil {
		statement += fmt.Sprintf("：指标 %s 峰值 %g%s %s阈值 %g%s", series.Metric, *series.Peak, displayUnit(series.Unit), highThresholdPhrase(series.Operator), *series.Threshold, displayUnit(series.Unit))
	}
	statement += "；异常原因（后端 ECS 进程或端口、安全组/网络 ACL、健康检查配置或节点故障）仍需后端主机与日志/trace 证据确认"
	return statement
}

func noHealthyBackendSummary(series *evidence.MetricEvidence) string {
	statement := fmt.Sprintf("已确认 ELB 无正常后端服务器：规则条件 %s %s %g%s 在窗口内命中 %d 个采样点",
		series.Metric, strings.TrimSpace(series.Operator), *series.Threshold, displayUnit(series.Unit), series.BreachPoints)
	if series.Last != nil {
		statement += fmt.Sprintf("，窗口末值 %g%s", *series.Last, displayUnit(series.Unit))
	}
	statement += "；无健康后端的原因（后端进程或端口、健康检查配置、组网或节点故障）仍需后端证据确认"
	return statement
}

func usageRootCauseCode(metric string) string {
	switch metric {
	case "l4_in_bps_usage", "l4_out_bps_usage":
		return "elb_bandwidth_saturation"
	case "l4_con_usage", "l4_new_con_usage", "l7_con_usage":
		return "elb_connection_saturation"
	case "l7_qps_usage":
		return "elb_qps_saturation"
	case "l4_in_pps_usage", "l4_out_pps_usage":
		return "elb_packet_rate_saturation"
	default:
		return ""
	}
}

func isLowWatermarkOperator(operator string) bool {
	switch strings.TrimSpace(operator) {
	case "<", "<=":
		return true
	default:
		return false
	}
}

func highWatermarkBreached(series *evidence.MetricEvidence) bool {
	if series == nil || series.Peak == nil || series.Threshold == nil {
		return false
	}
	switch strings.TrimSpace(series.Operator) {
	case ">":
		return *series.Peak > *series.Threshold
	case ">=":
		return *series.Peak >= *series.Threshold
	default:
		return false
	}
}

func primarySeries(items []engine.Evidence) (*evidence.MetricEvidence, string) {
	seen := map[string]bool{}
	for _, item := range items {
		if item.Status != "ok" {
			continue
		}
		if item.Purpose != "" && item.Purpose != "alert_metric" {
			continue
		}
		result := metricPayload(item.Payload)
		if result == nil {
			continue
		}
		for i := range result.Metrics {
			series := &result.Metrics[i]
			if !isPrimaryMetric(series.Metric) {
				continue
			}
			evidenceID := firstEvidenceID(series, result, item)
			key := evidenceID + "|" + strings.ToLower(strings.TrimSpace(series.Metric)) + "|" + labelsKey(series.Labels)
			if seen[key] {
				continue
			}
			seen[key] = true
			return series, evidenceID
		}
	}
	return nil, ""
}

func labelsKey(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	// 稳定顺序避免 map 遍历影响去重结果。
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	out := ""
	for _, key := range keys {
		out += key + "=" + labels[key] + ";"
	}
	return out
}
