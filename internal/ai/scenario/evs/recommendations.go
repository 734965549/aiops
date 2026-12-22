package evs

import "github.com/734965549/aiops/internal/ai/engine"

// Recommendations 返回 EVS 场景的平台建议模板。
// 安全措辞约束：只建议核对与待确认处置，不建议直接删除、卸载或扩容云硬盘。
func (s *Scenario) Recommendations(_ []engine.Fact, rootCause *engine.RootCause, _ []engine.Evidence) []engine.RecommendationItem {
	templates := []string{}
	code := ""
	if rootCause != nil {
		code = rootCause.Code
	}
	switch code {
	case "evs_volume_delete_event":
		templates = append(templates,
			"核对云硬盘删除事件是否符合预期变更或工单记录，确认云硬盘当前状态、挂载主机、快照/备份与是否仍可恢复。",
			"若为异常删除，优先保护快照与备份并评估业务数据影响；任何恢复、重建或回滚只生成待人工确认的处置计划。",
		)
	case "evs_volume_extend_event", "evs_volume_resize_event":
		templates = append(templates,
			"核对云硬盘扩容或容量调整事件是否符合预期变更/工单，确认卷容量、挂载主机与文件系统识别是否正常。",
			"确需在操作系统内扩展文件系统或调整挂载配置时，只生成带影响面和回退步骤的人工确认处置计划。",
		)
	case "evs_volume_attach_event", "evs_volume_detach_event", "evs_volume_retype_event":
		templates = append(templates,
			"核对该云硬盘事件是否符合预期变更/工单，确认卷当前状态、挂载主机、设备路径与业务侧是否出现 IO 异常。",
			"任何卸载、重新挂载或类型变更只生成待人工确认的处置计划。",
		)
	case "evs_disk_io_latency_high":
		templates = append(templates,
			"核对磁盘 IO 等待时延峰值时段的存储规格、读写吞吐、挂载主机负载与共享盘争用情况，区分业务 IO 突增与存储侧瓶颈。",
			"结合挂载主机日志、应用日志与近期变更验证驱动因；扩容、迁移或参数调整只生成待人工确认的处置计划。",
		)
	default:
		templates = append(templates,
			"核对云硬盘告警主指标、告警事件类型与事件规则条件，确认告警范围与发生时间。",
			"结合云硬盘状态、挂载主机拓扑、变更记录与应用日志验证影响；不得仅凭事件名称指认操作人或根因。",
		)
	}
	templates = append(templates, "不要直接删除、卸载或扩容云硬盘；确需处置时先形成带证据、影响面和回退步骤的人工确认计划。")
	out := make([]engine.RecommendationItem, 0, len(templates))
	for _, text := range templates {
		out = append(out, engine.RecommendationItem{Text: text, Source: "platform_rule"})
	}
	return out
}
