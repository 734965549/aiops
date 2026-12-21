package rdsconn

import (
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
)

// 连接使用率建议模板。安全措辞约束：连接饱和是状态不是根因；
// 不建议直接终止会话、重启数据库或立即调整 max_connections；
// 任何连接池/参数/容量变更只生成待人工确认的处置计划。
func (s *Scenario) Recommendations(facts []engine.Fact, rootCause *engine.RootCause, _ []engine.Evidence) []engine.RecommendationItem {
	sustained := false
	for _, fact := range facts {
		if strings.Contains(fact.Statement, "持续型") {
			sustained = true
			break
		}
	}
	templates := []string{
		"核对连接使用率峰值、窗口末值与 rds042_database_connections/active_connections 伴随指标，区分连接总量增长与活跃执行增长；当前不得仅凭连接使用率认定连接泄漏。",
		"复核历史会话状态分布，重点区分 idle、idle in transaction、active 与锁等待；application_name 只是客户端自报线索，不能单独用于指认应用。",
		"查询实例 max_connections 与超时参数真实值，并核对各应用连接池最大连接数、最小空闲连接、超时和重试配置，计算理论连接上限；未核对前不得指认某个连接池泄漏。",
		"把连接来源解析到工作负载后，再结合连接池/JVM 指标、应用日志和近期变更验证驱动因；未解析前保持应用归属未定。",
	}
	if sustained {
		templates = append(templates, "若证据最终确认是持续业务增长而不是泄漏或配置浪费，再评估调整 max_connections、连接池或实例容量；变更只生成待人工确认的处置计划。")
	} else {
		templates = append(templates, "若越限呈阵发型，优先关联峰值时段的定时任务、批处理、发布和重试风暴，暂不按容量不足处理。")
	}
	templates = append(templates, "不要直接终止会话或重启数据库；确需处置时先形成带证据、影响面和回退步骤的人工确认计划。")
	out := make([]engine.RecommendationItem, 0, len(templates))
	for _, text := range templates {
		out = append(out, engine.RecommendationItem{Text: text, Source: "platform_rule"})
	}
	return out
}
