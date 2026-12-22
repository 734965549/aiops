package dcs

import "github.com/734965549/aiops/internal/ai/engine"

// Recommendations 返回 DCS 场景的平台建议模板。
// 安全措辞约束：只建议核对与待确认处置，不建议直接清空数据或重启实例。
func (s *Scenario) Recommendations(_ []engine.Fact, rootCause *engine.RootCause, _ []engine.Evidence) []engine.RecommendationItem {
	templates := []string{}
	code := ""
	if rootCause != nil {
		code = rootCause.Code
	}
	switch code {
	case "dcs_memory_saturation":
		templates = append(templates,
			"核对实例内存使用率峰值时段的内存使用、key 数量、过期/淘汰策略与慢日志，区分 key 增长或大 key、未设置 TTL、内存碎片与规格不足。",
			"结合应用日志、trace 与近期变更验证写入来源；扩容规格或调整淘汰/过期策略只生成待人工确认的处置计划，不得建议直接清空数据。",
		)
	case "dcs_cpu_saturation":
		templates = append(templates,
			"核对实例 CPU 峰值时段的命令统计、慢查询、连接数与热点 key 访问，区分慢命令/大 key 操作、流量突增与规格不足。",
			"结合应用日志、trace 与近期变更验证驱动因；调整参数、优化命令或扩容只生成待人工确认的处置计划。",
		)
	default:
		templates = append(templates,
			"核对 DCS 告警主指标、内存/CPU 伴随指标与告警规则条件，确认告警范围与持续模式。",
			"结合关键指标、应用日志、trace 与近期变更验证驱动因；不得仅凭单一指标指认根因。",
		)
	}
	templates = append(templates, "不要直接清空数据、执行 FLUSHALL/FLUSHDB 或重启实例；确需处置时先形成带证据、影响面和回退步骤的人工确认计划。")
	out := make([]engine.RecommendationItem, 0, len(templates))
	for _, text := range templates {
		out = append(out, engine.RecommendationItem{Text: text, Source: "platform_rule"})
	}
	return out
}
