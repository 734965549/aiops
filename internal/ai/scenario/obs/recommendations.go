package obs

import "github.com/734965549/aiops/internal/ai/engine"

// Recommendations 返回 OBS 场景的平台建议模板。
func (s *Scenario) Recommendations(_ []engine.Fact, rootCause *engine.RootCause, _ []engine.Evidence) []engine.RecommendationItem {
	templates := []string{}
	code := ""
	if rootCause != nil {
		code = rootCause.Code
	}
	switch code {
	case "obs_bucket_policy_event", "obs_bucket_acl_event":
		templates = append(templates,
			"核对桶策略/ACL 变更事件是否符合预期工单或变更记录，确认当前桶策略、ACL 与公开访问状态。",
			"检查访问日志与权限审计；若为异常变更，回滚或收紧策略只生成待人工确认的处置计划。",
		)
	case "obs_bucket_delete_event":
		templates = append(templates,
			"核对桶删除事件是否符合预期变更/工单，确认桶状态、备份/复制与业务影响；任何删除或恢复操作只生成待人工确认的处置计划。",
		)
	case "obs_put_latency_high":
		templates = append(templates,
			"核对时延峰值时段的对象存储请求量、对象大小、热点访问、网络与业务流量变化，区分业务突增、存储侧抖动与容量瓶颈。",
			"结合应用日志、trace 与近期变更验证驱动因；任何配置或容量变更只生成待人工确认的处置计划。",
		)
	default:
		templates = append(templates,
			"核对 OBS 告警主指标/事件类型、桶状态、规则条件与相关时段访问日志和变更记录。",
			"结合应用日志、trace 与近期变更验证驱动因；不得仅凭事件名称指认操作人或根因。",
		)
	}
	templates = append(templates, "不要直接删除桶、修改桶策略或 ACL；确需处置时先形成带证据、影响面和回退步骤的人工确认计划。")
	out := make([]engine.RecommendationItem, 0, len(templates))
	for _, text := range templates {
		out = append(out, engine.RecommendationItem{Text: text, Source: "platform_rule"})
	}
	return out
}
