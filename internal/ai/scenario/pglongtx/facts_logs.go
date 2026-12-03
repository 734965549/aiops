package pglongtx

import (
	"fmt"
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
	for i, entry := range dbLog.ErrorLogs {
		if errorFacts >= 3 {
			break
		}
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
	return facts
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
		facts = append(facts, engine.Fact{
			Kind:        "application_log",
			Statement:   strings.Join(parts, "；"),
			EvidenceIDs: []string{appLog.EvidenceID},
			Pointer:     fmt.Sprintf("/entries/%d", i),
		})
	}
	return facts
}
