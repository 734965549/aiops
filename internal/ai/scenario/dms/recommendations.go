package dms

import "github.com/734965549/aiops/internal/ai/engine"

// Recommendations 返回 DMS 场景的平台建议模板。
// 安全措辞约束：只建议核对与待确认处置，不建议直接删除 topic、
// 重置消费偏移或重启实例。
func (s *Scenario) Recommendations(_ []engine.Fact, rootCause *engine.RootCause, _ []engine.Evidence) []engine.RecommendationItem {
	templates := []string{}
	code := ""
	if rootCause != nil {
		code = rootCause.Code
	}
	switch code {
	case "dms_partition_count_high":
		templates = append(templates,
			"核对实例分区配额与当前分区分布，结合分区级消息堆积与生产/消费吞吐判断是业务增长、分区设计不合理还是配额接近上限。",
			"扩分区或调整 Topic 配置只生成待人工确认的处置计划；不得建议直接删除 Topic 或重置消费偏移。",
		)
	case "dms_message_backlog_high":
		templates = append(templates,
			"核对消费组各分区 lag 与消费速率，确认消费者是否在线、是否频繁重平衡或处理报错，区分生产突增、消费变慢与分区倾斜。",
			"结合消费者应用日志、trace 与告警前变更验证驱动因；扩容消费者或调整消费策略只生成待人工确认的处置计划。",
		)
	case "dms_bandwidth_saturation":
		templates = append(templates,
			"核对峰值时段实例入/出带宽、消息速率与业务流量变化，区分流量突增、消息体变大、消费者异常重试与实例规格不足。",
			"结合日志、trace 与变更记录验证驱动因；规格调整或限流只生成待人工确认的处置计划。",
		)
	default:
		templates = append(templates,
			"核对 DMS 告警主指标、分区/消息堆积/带宽伴随指标与告警规则条件，确认告警范围与持续模式。",
			"结合消费组 lag、实例指标、应用日志、trace 与近期变更验证驱动因；不得仅凭单一指标指认根因。",
		)
	}
	templates = append(templates, "不要直接删除 Topic、重置消费偏移或重启实例；确需处置时先形成带证据、影响面和回退步骤的人工确认计划。")
	out := make([]engine.RecommendationItem, 0, len(templates))
	for _, text := range templates {
		out = append(out, engine.RecommendationItem{Text: text, Source: "platform_rule"})
	}
	return out
}
