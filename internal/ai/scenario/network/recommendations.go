package network

import "github.com/734965549/aiops/internal/ai/engine"

// Recommendations 返回网络资源场景的平台建议模板。只建议核对与待确认处置，
// 不建议直接修改安全组、路由表、带宽或删除网络资源。
func (s *Scenario) Recommendations(_ []engine.Fact, rootCause *engine.RootCause, _ []engine.Evidence) []engine.RecommendationItem {
	templates := []string{}
	code := ""
	if rootCause != nil {
		code = rootCause.Code
	}
	switch code {
	case "network_capacity_saturation":
		templates = append(templates,
			"核对告警时段带宽/连接/PPS 使用率曲线与业务流量变化，区分业务突增、容量不足、异常流量或后端处理变慢。",
			"结合拓扑、应用日志、调用链与近期变更确认流量来源；扩容、限流或规格调整只生成待人工确认的处置计划。",
		)
	case "network_latency_high":
		templates = append(templates,
			"核对 RTT/延迟指标峰值时段的探测目标、网络路径、跨地域链路与对端服务状态，区分网络抖动、丢包与对端变慢。",
			"结合调用链、应用日志、拓扑与近期变更定位延迟来源；路由或带宽调整只生成待人工确认的处置计划。",
		)
	case "network_packet_loss_or_error":
		templates = append(templates,
			"核对丢包/错误/重传指标峰值时段的链路、安全组/ACL、对端服务与流量模式，区分网络故障、攻击与配置变更。",
			"结合日志、trace、拓扑与变更记录验证驱动因；网络配置变更只生成待人工确认的处置计划。",
		)
	case "network_resource_alert_event":
		templates = append(templates,
			"核对网络资源告警事件类型、发生时间与规则条件，确认资源当前状态、关联拓扑与业务影响范围。",
			"结合日志、trace 与近期变更补充证据；不得仅凭事件名称指认配置变更或对端根因。",
		)
	default:
		templates = append(templates,
			"核对网络资源告警主指标、峰值时段与伴随指标，确认告警范围与持续模式。",
			"结合拓扑、应用日志、调用链与近期变更验证驱动因；不得仅凭单一指标指认根因。",
		)
	}
	templates = append(templates, "不要直接修改安全组、路由表、带宽或删除网络资源；确需处置时先形成带证据、影响面和回退步骤的人工确认计划。")
	out := make([]engine.RecommendationItem, 0, len(templates))
	for _, text := range templates {
		out = append(out, engine.RecommendationItem{Text: text, Source: "platform_rule"})
	}
	return out
}
