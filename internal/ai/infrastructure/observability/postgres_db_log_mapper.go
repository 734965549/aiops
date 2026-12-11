package observability

import (
	"net"
	"regexp"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	rdsmodel "github.com/huaweicloud/huaweicloud-sdk-go-v3/services/rds/v3/model"
)

// 慢日志/错误日志脱敏口径与历史会话一致：用户只留 hash、客户端只留网段或地址摘要、
// SQL 原文不落库。慢日志 query_sample 走 sanitizePostgresSQL 字面量/注释剥离；
// 错误日志 content 不剥离单引号内容（错误消息中单引号多为约束/对象名，是诊断关键），
// 但 STATEMENT 续行一律丢弃（那里才有未脱敏 SQL），IP 与 user 引用内联脱敏。

var (
	postgresLogIPv4Pattern = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	// user "name" / user=name / for user "name" 是 PostgreSQL 日志中最常见的用户引用形式。
	postgresLogUserQuotedPattern = regexp.MustCompile(`(?i)\buser\s+"[^"]+"`)
	postgresLogUserEqualPattern  = regexp.MustCompile(`(?i)\buser=([^\s,]+)`)
	// DETAIL 键值形态：(col)=(value)，值部分统一掩码；死锁 DETAIL 的
	// PID/事务号/锁类型不含该形态，掩码不影响锁链可读性。
	postgresLogDetailKeyValuePattern = regexp.MustCompile(`\)=\([^)]*\)`)
	// 级别标记（大写 + 冒号 + 空白）：log_line_prefix 与消息正文的分界。
	postgresLogLevelPrefixPattern = regexp.MustCompile(`\b(?:LOG|ERROR|FATAL|PANIC|WARNING|NOTICE|INFO|DEBUG[1-5]?):\s+`)
)

func mapPostgresSlowLogEntry(item rdsmodel.SlowLog) aiapp.PostgresSlowLogEntry {
	operation, summary := summarizePostgresSQL(item.QuerySample)
	return aiapp.PostgresSlowLogEntry{
		StartTime:     truncatePostgresText(item.StartTime, 64),
		DatabaseName:  truncatePostgresText(item.Database, 128),
		UserHash:      hashPostgresIdentity(item.Users, "u"),
		ClientAddress: maskPostgresClientAddress(item.ClientIp),
		Type:          truncatePostgresText(item.Type, 32),
		Count:         truncatePostgresText(item.Count, 32),
		Time:          truncatePostgresText(item.Time, 32),
		LockTime:      truncatePostgresText(item.LockTime, 32),
		RowsSent:      truncatePostgresText(item.RowsSent, 32),
		RowsExamined:  truncatePostgresText(item.RowsExamined, 32),
		SQLOperation:  operation,
		SQLHash:       hashPostgresSQL(item.QuerySample),
		SQLSummary:    summary,
	}
}

// postgresErrorLogEntrySkippable 判断 RDS 错误日志条目是否应整条跳过。
// RDS 把 PostgreSQL 多行日志事件的续行拆成独立条目返回：level=STATEMENT 的条目
// 其 content 就是未脱敏 SQL 原文本身，level=HINT 无诊断价值；两者一律不进入证据，
// 与"STATEMENT/HINT 内容不落库"的契约口径一致。
func postgresErrorLogEntrySkippable(level string) bool {
	switch strings.ToUpper(strings.TrimSpace(level)) {
	case "STATEMENT", "HINT":
		return true
	}
	return false
}

func mapPostgresErrorLogEntry(item rdsmodel.ErrorLog) aiapp.PostgresErrorLogEntry {
	content := truncatePostgresText(item.Content, 4096)
	primary, detail, hasDetail, hasStatement := splitPostgresErrorLogContent(content)
	entry := aiapp.PostgresErrorLogEntry{
		Time:           truncatePostgresText(item.Time, 64),
		Level:          truncatePostgresText(item.Level, 32),
		ContentSummary: truncatePostgresText(sanitizePostgresErrorLogText(stripPostgresLogPrefix(primary)), 300),
		HasDetail:      hasDetail,
		HasStatement:   hasStatement,
	}
	if detail != "" {
		entry.DetailSummary = truncatePostgresText(sanitizePostgresErrorLogText(detail), 500)
	}
	entry.ErrorClass = classifyPostgresErrorLog(entry.Level, primary)
	// pid 在脱敏前从原始首行解析：前缀里的 [pid] 不含敏感信息，只保留数字，不保留前缀文本。
	if pid, _, ok := evidence.ParsePostgresLogPID(content); ok {
		entry.Pid = pid
	}
	return entry
}

// stripPostgresLogPrefix 去掉 log_line_prefix（时间、客户端地址、user@db、pid 等）：
// 级别标记 `LOG:`/`FATAL:` 之前的内容不是诊断消息，且可能含用户名、库名与客户端地址；
// pid 已在 mapPostgresErrorLogEntry 中先行解析。无级别标记时保持原文。
func stripPostgresLogPrefix(primary string) string {
	loc := postgresLogLevelPrefixPattern.FindStringIndex(primary)
	if loc == nil || loc[0] == 0 || loc[0] > 300 {
		return primary
	}
	return strings.TrimSpace(primary[loc[1]:])
}

// splitPostgresErrorLogContent 拆分错误日志事件：首行为主消息，
// DETAIL/CONTEXT 续行去前缀后合并进 detail（STATEMENT/HINT 内容一律丢弃）。
// RDS 导出可能是单行事件也可能是多行事件，两种形态都按同一规则处理。
func splitPostgresErrorLogContent(content string) (primary, detail string, hasDetail, hasStatement bool) {
	lines := strings.Split(content, "\n")
	primary = strings.TrimSpace(lines[0])
	detailParts := make([]string, 0, len(lines))
	for _, line := range lines[1:] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		upper := strings.ToUpper(trimmed)
		switch {
		case strings.HasPrefix(upper, "STATEMENT:"):
			hasStatement = true
		case strings.HasPrefix(upper, "HINT:"):
			// HINT 通常是通用建议，不含证据级事实，首版不保留。
		case strings.HasPrefix(upper, "DETAIL:"):
			hasDetail = true
			detailParts = append(detailParts, strings.TrimSpace(trimmed[len("DETAIL:"):]))
		case strings.HasPrefix(upper, "CONTEXT:"):
			hasDetail = true
			detailParts = append(detailParts, strings.TrimSpace(trimmed[len("CONTEXT:"):]))
		default:
			// 裸续行（无 recognized 前缀）无法可靠归类，保守丢弃。
		}
	}
	// 主行内嵌 " STATEMENT: " 时从该处截断：其后的内容是未脱敏 SQL，绝不进证据。
	if idx := strings.Index(strings.ToUpper(primary), " STATEMENT: "); idx >= 0 {
		hasStatement = true
		primary = strings.TrimSpace(primary[:idx])
	}
	// 单行形态：DETAIL 可能以独立条目出现，此时该行本身就是 DETAIL 消息，
	// 由上层按 level 字段判断；这里只对主行内嵌 " DETAIL: " 的少见形态兜底。
	if idx := strings.Index(strings.ToUpper(primary), " DETAIL: "); idx >= 0 {
		hasDetail = true
		detailParts = append(detailParts, strings.TrimSpace(primary[idx+len(" DETAIL: "):]))
		primary = strings.TrimSpace(primary[:idx])
	}
	return primary, strings.Join(detailParts, "；"), hasDetail, hasStatement
}

// sanitizePostgresErrorLogText 内联脱敏：IP 地址掩码、user 引用 hash。
// 不剥离单引号内容：错误消息中的单引号对象多为约束/索引/关系名，属于
// design §6.2 认可留证的“必要对象信息”；业务参数只出现在 STATEMENT 中，已被丢弃。
func sanitizePostgresErrorLogText(text string) string {
	text = postgresLogDetailKeyValuePattern.ReplaceAllString(text, "=(?)")
	text = postgresLogIPv4Pattern.ReplaceAllStringFunc(text, func(ip string) string {
		if parsed := net.ParseIP(ip); parsed == nil {
			return ip
		}
		return maskPostgresClientAddress(ip)
	})
	text = postgresLogUserQuotedPattern.ReplaceAllStringFunc(text, func(match string) string {
		name := strings.TrimSpace(match[strings.Index(match, `"`)+1 : strings.LastIndex(match, `"`)])
		return `user "` + hashPostgresIdentity(name, "u") + `"`
	})
	text = postgresLogUserEqualPattern.ReplaceAllStringFunc(text, func(match string) string {
		idx := strings.Index(match, "=")
		return match[:idx+1] + hashPostgresIdentity(match[idx+1:], "u")
	})
	return strings.Join(strings.Fields(text), " ")
}

// classifyPostgresErrorLog 按固定规则对首行文本确定性分类。
// 分类只陈述可判定信号，未命中为 other；它不是根因结论，顺序即优先级。
func classifyPostgresErrorLog(level, primary string) string {
	text := strings.ToLower(primary)
	switch {
	case strings.Contains(text, "deadlock detected"):
		return "deadlock_detected"
	case strings.Contains(text, "due to lock timeout"):
		return "lock_timeout"
	case strings.Contains(text, "still waiting for") && strings.Contains(text, "lock"):
		return "lock_wait_signal"
	case strings.Contains(text, "acquired") && strings.Contains(text, "lock") && strings.Contains(text, "after waiting"):
		return "lock_wait_signal"
	case strings.Contains(text, "terminating connection due to idle-session timeout"):
		return "idle_session_timeout"
	case strings.Contains(text, "statement timeout"):
		return "statement_timeout"
	case strings.Contains(text, "authentication failed"):
		return "auth_failure"
	case strings.Contains(text, "out of memory") || strings.Contains(text, "memory exhausted"):
		return "out_of_memory"
	case strings.Contains(text, "terminating connection") ||
		strings.Contains(text, "connection reset") ||
		strings.Contains(text, "could not receive data from client") ||
		strings.Contains(text, "could not send data to client") ||
		strings.Contains(text, "connection terminated") ||
		strings.Contains(text, "unexpected eof"):
		return "connection_issue"
	case strings.Contains(text, "checkpoint"):
		return "checkpoint_activity"
	case strings.Contains(text, "autovacuum"):
		return "autovacuum"
	case strings.Contains(text, "shutting down") || strings.Contains(text, "shut down") ||
		strings.Contains(text, "starting up") || strings.Contains(text, "crash") ||
		strings.Contains(text, "recovery") || strings.Contains(text, "restart"):
		return "instance_lifecycle"
	default:
		if strings.EqualFold(strings.TrimSpace(level), "PANIC") || strings.EqualFold(strings.TrimSpace(level), "FATAL") {
			return "severe_other"
		}
		return "other"
	}
}
