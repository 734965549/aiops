package ecsproc

import "github.com/734965549/aiops/internal/ai/engine"

// Recommendations 返回 ECS 进程场景的平台建议模板。
// 安全措辞约束：只建议核对与待确认处置，不建议直接 kill 进程或重启实例。
func (s *Scenario) Recommendations(_ []engine.Fact, rootCause *engine.RootCause, _ []engine.Evidence) []engine.RecommendationItem {
	templates := []string{}
	code := ""
	if rootCause != nil {
		code = rootCause.Code
	}
	switch code {
	case "ecs_proc_zombie_high":
		templates = append(templates,
			"核对告警时段实例的进程列表与父进程（PPID）关系，确认僵尸进程来源、数量变化及是否伴随应用发布/任务异常。",
			"检查应用日志与进程管理逻辑（子进程回收/wait、容器 PID 1 或 supervisor 配置）；清理进程或重启实例只生成待人工确认的处置计划。",
		)
	default:
		templates = append(templates,
			"核对 ECS 进程指标与主机资源伴随指标，确认告警范围与持续模式。",
			"结合进程级指标、应用日志、trace 与近期变更验证驱动因；不得仅凭单一指标指认根因。",
		)
	}
	templates = append(templates, "不要直接 kill 进程或重启实例；确需处置时先形成带证据、影响面和回退步骤的人工确认计划。")
	out := make([]engine.RecommendationItem, 0, len(templates))
	for _, text := range templates {
		out = append(out, engine.RecommendationItem{Text: text, Source: "platform_rule"})
	}
	return out
}
