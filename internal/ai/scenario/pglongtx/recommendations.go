package pglongtx

import (
	"fmt"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// PG 长事务建议模板（迁移自 postgresDiagnosisRecommendations，adr 决策 1：
// 建议模板由场景包数据驱动）。安全措辞保真：自报名不作权威归属、
// 不直接 kill 会话、处置只生成待人工确认计划、证据不足不直接调参。

// Recommendations 实现 engine.Scenario；根因码分支分发，统计样本来自证据。
func (s *Scenario) Recommendations(facts []engine.Fact, rootCause *engine.RootCause, items []engine.Evidence) []engine.RecommendationItem {
	code := ""
	if rootCause != nil {
		code = rootCause.Code
	}
	var templates []string
	switch code {
	case "idle_in_transaction":
		templates = idleRecommendations(activityPayload(items))
	case "active_long_query":
		templates = activeLongQueryRecommendations(activityPayload(items))
	case "lock_wait":
		templates = lockWaitRecommendations(facts)
	default:
		templates = []string{"补齐 RDS 历史会话、等待事件和 Top SQL 证据；证据不足时不直接调整根因相关阈值或执行终止操作。"}
	}
	out := make([]engine.RecommendationItem, 0, len(templates))
	for _, text := range templates {
		out = append(out, engine.RecommendationItem{Text: text, Source: "platform_rule"})
	}
	return out
}

func idleRecommendations(activity *evidence.PostgresEvidenceResult) []string {
	if stats := summarizeByStatus(activity, "idle in transaction", false); stats != nil && stats.count > 0 {
		target := "相关应用"
		if stats.sample.AppName != "" {
			target = "application_name 自报为「" + stats.sample.AppName + "」的连接方"
		}
		reference := "最长空闲事务"
		if stats.sample.QueryID != "" {
			reference = "Query ID " + stats.sample.QueryID
			if stats.sample.SQLSummary != "" {
				reference += "（" + stats.sample.SQLSummary + "）"
			}
		} else if stats.sample.SQLSummary != "" {
			reference = "脱敏 SQL " + stats.sample.SQLSummary
		}
		return []string{
			fmt.Sprintf("在%s中核对%s所属事务边界，确认提交/回滚与连接归还路径；需要终止事务时，只生成待人工确认的处置计划。", target, reference),
			fmt.Sprintf("检查%s的连接池和事务配置：autoCommit、事务提交/回滚和连接归还路径是否异常，%s。", target, statementTimeoutHint(stats.sample)),
			"补齐该服务真实 service.name 的应用日志后复核同事务窗口；当前不得直接认定代码缺陷或执行 kill。",
		}
	}
	return []string{"按会话 Query ID、脱敏 SQL 摘要和应用名核对提交/回滚及连接池归还路径，并补充同事务窗口的应用日志；需要终止事务时，只生成待人工确认的处置计划。"}
}

func activeLongQueryRecommendations(activity *evidence.PostgresEvidenceResult) []string {
	reference := activeReference(summarizeByStatus(activity, "active", true))
	return []string{
		fmt.Sprintf("按%s核对执行计划、等待事件和资源瓶颈，不直接认定慢 SQL 的具体原因。", reference),
		"若伴随 CPU、内存、连接或 IO 饱和，先验证资源瓶颈是否为伴随因素；证据不足时不直接调整参数。",
	}
}

func lockWaitRecommendations(facts []engine.Fact) []string {
	for _, fact := range facts {
		if strings.HasPrefix(fact.Statement, "锁阻塞关系：") {
			return []string{fact.Statement + "；核对两侧事务边界与应用调用链，不直接 kill 会话；需要处置时进入 Execution 人工确认。"}
		}
	}
	return []string{"核对 blocked / blocking PID 对应事务，不直接 kill 会话；需要处置时进入 Execution 人工确认。"}
}

// statementTimeoutHint 迁移自 postgresStatementTimeoutHint。
func statementTimeoutHint(sample evidence.PostgresSession) string {
	if strings.Contains(strings.ToLower(sample.SQLSummary), "statement_timeout") {
		return "重点确认 statement_timeout 的设置位置：是否在同一事务内执行且后续未提交/回滚"
	}
	return "同时核对 statement_timeout 等超时参数的设置位置是否会意外开启事务"
}

// activeReference 迁移自 postgresActiveReference。
func activeReference(stats *statusSummary) string {
	if stats == nil {
		return "目标 Query ID"
	}
	if stats.sample.QueryID != "" {
		if stats.sample.SQLSummary != "" {
			return "Query ID " + stats.sample.QueryID + "（" + stats.sample.SQLSummary + "）"
		}
		return "Query ID " + stats.sample.QueryID
	}
	if stats.sample.SQLSummary != "" {
		return "脱敏 SQL " + stats.sample.SQLSummary
	}
	return "最长活跃事务"
}
