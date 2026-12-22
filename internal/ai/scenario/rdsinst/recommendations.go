package rdsinst

import "github.com/734965549/aiops/internal/ai/engine"

// Recommendations 返回 RDS 通用场景的平台建议模板。
// 安全措辞约束：只建议核对与待确认处置，不建议直接重启实例、删除数据或改参数。
func (s *Scenario) Recommendations(_ []engine.Fact, rootCause *engine.RootCause, _ []engine.Evidence) []engine.RecommendationItem {
	templates := []string{}
	code := ""
	if rootCause != nil {
		code = rootCause.Code
	}
	switch code {
	case "rds_disk_saturation", "rds_disk_full_event":
		templates = append(templates,
			"核对实例磁盘使用率与增长趋势、数据库日志/大对象/备份与临时文件占用，确认是否存在自动清理失败或数据异常增长。",
			"清理、扩容或参数调整只生成待人工确认的处置计划，不得直接删除数据或文件；实例磁盘满事件优先确认业务可用性与最近备份。",
		)
	case "rds_disk_full_recovered_event":
		templates = append(templates,
			"确认磁盘空间恢复的处置动作与当前余量，复盘此前磁盘增长来源与告警时间线，避免仅把恢复通知当作根因结论。",
		)
	case "rds_slow_query_high":
		templates = append(templates,
			"结合 Top SQL、等待事件、数据库日志与参数核对慢查询集中来源，区分缺失索引、执行计划回归、锁等待、IO/资源瓶颈与流量变化。",
			"索引、SQL 或参数调整只生成待人工确认的处置计划。",
		)
	case "rds_replication_lag_high":
		templates = append(templates,
			"核对主备复制延迟峰值时段的主库写入压力、备库回放、网络与备份/大事务情况，确认是否与 DDL、批处理或发布相关。",
			"主备切换、参数调整或限流只生成待人工确认的处置计划。",
		)
	case "rds_cpu_saturation", "rds_memory_saturation", "rds_disk_latency_high", "rds_lock_count_high":
		templates = append(templates,
			"核对告警时段实例 CPU/内存/IO/锁伴随指标、Top SQL、会话现场与数据库日志，定位资源消耗或锁阻塞来源。",
			"规格、参数、连接池或 SQL 优化只生成待人工确认的处置计划。",
		)
	case "rds_instance_restarted_event", "rds_instance_recovered_event", "rds_instance_faulty_event", "rds_instance_failover_event":
		templates = append(templates,
			"核对实例事件时间线与数据库日志、最近变更/运维工单，确认重启、故障、恢复或切换的原因与业务影响。",
			"任何重启、主备切换或参数变更只生成待人工确认的处置计划。",
		)
	default:
		templates = append(templates,
			"核对 RDS 告警主指标/事件类型、实例状态、规则条件与相关时段数据库日志和会话现场。",
			"结合伴随指标、日志/trace 与近期变更验证驱动因；不得仅凭单一指标或事件名称指认根因。",
		)
	}
	templates = append(templates, "不要直接重启实例、删除数据或修改参数；确需处置时先形成带证据、影响面和回退步骤的人工确认计划。")
	out := make([]engine.RecommendationItem, 0, len(templates))
	for _, text := range templates {
		out = append(out, engine.RecommendationItem{Text: text, Source: "platform_rule"})
	}
	return out
}
