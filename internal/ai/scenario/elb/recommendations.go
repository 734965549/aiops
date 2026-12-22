package elb

import "github.com/734965549/aiops/internal/ai/engine"

// Recommendations 返回 ELB 场景的平台建议模板。
// 安全措辞约束：只建议核对与待确认处置，不建议直接重启实例或修改负载均衡配置。
func (s *Scenario) Recommendations(_ []engine.Fact, rootCause *engine.RootCause, _ []engine.Evidence) []engine.RecommendationItem {
	templates := []string{}
	code := ""
	if rootCause != nil {
		code = rootCause.Code
	}
	switch code {
	case "elb_backend_health_abnormal":
		templates = append(templates,
			"核对 ELB 后端主机组健康检查配置（监听端口、检查路径、超时与健康/不健康阈值）以及异常后端 ECS 列表；确认后端 ECS 进程存活、端口监听、安全组/网络 ACL 与节点状态。",
			"结合后端 ECS 的 CPU/内存/IO/进程指标、应用日志、调用链与告警前变更时间线，判断是单实例进程故障、批量摘除、健康检查配置不匹配还是网络分区；无后端证据前不得指认具体驱动因。",
		)
	case "elb_backend_health_recovered":
		templates = append(templates,
			"确认恢复事件对应后端当前已稳定健康，并复盘此前异常时段的后端 ECS 指标、应用日志、调用链与变更记录，避免把恢复通知误当成根因结论。",
			"若异常反复出现，核对健康检查阈值、后端扩容/发布节奏和后端节点负载；任何配置调整只生成待人工确认的处置计划。",
		)
	case "elb_bandwidth_saturation":
		templates = append(templates,
			"核对峰值时段 ELB 入/出带宽使用率、后端正常/异常服务器数量与业务流量变化，区分业务突增、容量不足、异常流量或后端带宽瓶颈。",
			"结合调用链、日志与近期变更验证带宽冲高来源；扩容或规格调整只生成待人工确认的处置计划。",
		)
	case "elb_connection_saturation":
		templates = append(templates,
			"核对并发连接使用率峰值时段的后端连接处理能力、超时重试、长连接/keepalive 配置与后端服务日志，区分连接泄漏、流量增长与容量不足。",
			"结合 trace 与后端 ECS/应用指标确认连接来源；参数或容量变更只生成待人工确认的处置计划。",
		)
	case "elb_qps_saturation":
		templates = append(templates,
			"核对 QPS 使用率峰值时段的业务流量、后端响应时间与错误率，确认是否存在流量突增或后端处理变慢导致排队。",
			"结合日志、trace 与变更记录验证驱动因；扩容或限流调整只生成待人工确认的处置计划。",
		)
	default:
		templates = append(templates,
			"核对 ELB 告警主指标、后端服务器健康数量与带宽/连接/QPS 伴随指标，确认告警范围与持续模式。",
			"结合后端 ECS 指标、应用日志、调用链、拓扑与近期变更验证驱动因；不得仅凭单一指标指认根因。",
		)
	}
	templates = append(templates, "不要直接重启实例或修改负载均衡配置；确需处置时先形成带证据、影响面和回退步骤的人工确认计划。")
	out := make([]engine.RecommendationItem, 0, len(templates))
	for _, text := range templates {
		out = append(out, engine.RecommendationItem{Text: text, Source: "platform_rule"})
	}
	return out
}
