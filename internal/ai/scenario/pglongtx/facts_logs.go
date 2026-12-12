package pglongtx

import (
	"fmt"
	"sort"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// dbLogFacts 迁移自 postgresDBLogFacts：慢日志保留云上原始字符串口径，
// 错误日志引用确定性分类与脱敏摘要。
func dbLogFacts(dbLog *evidence.PostgresDBLogEvidenceResult) []engine.Fact {
	if dbLog == nil || dbLog.Status != evidence.EvidenceStatusOK || dbLog.EvidenceID == "" {
		return nil
	}
	facts := make([]engine.Fact, 0, 6)
	for i, entry := range dbLog.SlowLogs {
		if len(facts) >= 3 {
			break
		}
		parts := []string{"慢日志统计"}
		if entry.Type != "" {
			parts = append(parts, "类型 "+entry.Type)
		}
		if entry.Count != "" {
			parts = append(parts, "执行次数 "+entry.Count)
		}
		if entry.Time != "" {
			parts = append(parts, "总耗时（云上原始值）"+entry.Time)
		}
		if entry.LockTime != "" && entry.LockTime != "0" {
			parts = append(parts, "锁等待（云上原始值）"+entry.LockTime)
		}
		if entry.SQLSummary != "" {
			parts = append(parts, "脱敏 SQL 摘要 "+entry.SQLSummary)
		}
		if entry.StartTime != "" {
			parts = append(parts, "采样时间 "+entry.StartTime)
		}
		if entry.DatabaseName != "" {
			parts = append(parts, "数据库 "+entry.DatabaseName)
		}
		facts = append(facts, engine.Fact{
			Kind:        "postgres_slow_log",
			Statement:   strings.Join(parts, "；"),
			EvidenceIDs: []string{dbLog.EvidenceID},
			Pointer:     fmt.Sprintf("/slow_logs/%d", i),
		})
	}
	errorFacts := 0
	for _, i := range prioritizedErrorLogIndexes(dbLog.ErrorLogs, 3) {
		entry := dbLog.ErrorLogs[i]
		parts := []string{"数据库错误日志"}
		if entry.Level != "" {
			parts = append(parts, "级别 "+entry.Level)
		}
		if entry.ErrorClass != "" {
			parts = append(parts, "分类 "+entry.ErrorClass)
		}
		if entry.ContentSummary != "" {
			parts = append(parts, "脱敏摘要 "+entry.ContentSummary)
		}
		if entry.Time != "" {
			parts = append(parts, "时间 "+entry.Time)
		}
		facts = append(facts, engine.Fact{
			Kind:        "postgres_error_log",
			Statement:   strings.Join(parts, "；"),
			EvidenceIDs: []string{dbLog.EvidenceID},
			Pointer:     fmt.Sprintf("/error_logs/%d", i),
		})
		errorFacts++
	}
	facts = append(facts, sessionEndFacts(dbLog)...)
	return facts
}

// prioritizedErrorLogIndexes 选出最多 limit 条错误日志：先取平台已分类（非 other）的条目，
// 不足时按原顺序补齐。日志上限放大到 1000 条后，不能让窗口头部的噪声条目挤掉分类命中的信号。
func prioritizedErrorLogIndexes(entries []evidence.PostgresErrorLogEntry, limit int) []int {
	picked := make([]int, 0, limit)
	used := map[int]bool{}
	for i, entry := range entries {
		if len(picked) >= limit {
			return picked
		}
		if entry.ErrorClass != "" && entry.ErrorClass != "other" {
			picked = append(picked, i)
			used[i] = true
		}
	}
	for i := range entries {
		if len(picked) >= limit {
			break
		}
		if !used[i] {
			picked = append(picked, i)
		}
	}
	sort.Ints(picked)
	return picked
}

// appLogFacts 迁移自 postgresApplicationLogFacts：优先 ERROR/WARN 级别条目，
// 不足时按原顺序补齐，聚焦异常信号。
func appLogFacts(appLog *evidence.ApplicationLogEvidenceResult) []engine.Fact {
	if appLog == nil || appLog.Status != evidence.EvidenceStatusOK || appLog.EvidenceID == "" {
		return nil
	}
	pick := []int{}
	for i, entry := range appLog.Entries {
		sev := strings.ToUpper(entry.Severity)
		if strings.Contains(sev, "ERROR") || strings.Contains(sev, "WARN") || strings.Contains(sev, "FATAL") {
			pick = append(pick, i)
		}
		if len(pick) >= 3 {
			break
		}
	}
	for i := range appLog.Entries {
		if len(pick) >= 3 {
			break
		}
		picked := false
		for _, j := range pick {
			if j == i {
				picked = true
				break
			}
		}
		if !picked {
			pick = append(pick, i)
		}
	}
	facts := make([]engine.Fact, 0, len(pick))
	for _, i := range pick {
		entry := appLog.Entries[i]
		parts := []string{"应用日志"}
		if entry.Service != "" {
			parts = append(parts, "服务 "+entry.Service)
		}
		if entry.Severity != "" {
			parts = append(parts, "级别 "+entry.Severity)
		}
		if entry.Timestamp != "" {
			parts = append(parts, "时间 "+entry.Timestamp)
		}
		if entry.BodySummary != "" {
			parts = append(parts, "脱敏摘要 "+entry.BodySummary)
		}
		if entry.TraceID != "" {
			parts = append(parts, "Trace ID "+entry.TraceID)
		}
		if entry.MatchedWorkload != "" {
			// 工作负载锚定检索经 k8sattributes 资源属性过滤，条目归属不依赖自报 service.name。
			parts = append(parts, "经工作负载 "+entry.MatchedWorkload+" 锚定检索（基础设施属性过滤，不依赖自报名称）")
		}
		facts = append(facts, engine.Fact{
			Kind:        "application_log",
			Statement:   strings.Join(parts, "；"),
			EvidenceIDs: []string{appLog.EvidenceID},
			Pointer:     fmt.Sprintf("/entries/%d", i),
		})
	}
	return facts
}
