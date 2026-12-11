package evidence

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 会话结束方式推导（证据完备性 design §6.2，P0-3）。
//
// 输入是已脱敏的错误日志条目与会话生命周期；输出只含 pid、结束类别、时间、
// 可选会话时长与已脱敏首行摘要。STATEMENT 级内容在采集阶段已被丢弃，这里不会重新引入。

// postgresMaxBackendPID 是 Linux 默认上限（pid_max 最大 2^22）；超出视为误匹配。
const postgresMaxBackendPID = 4194304

var (
	// 常见 log_line_prefix 形态：`%m [%p] `、`%t:%r:%u@%d:[%p]:`、`%p-%l `。
	// 只在首行前缀区（遇到级别标记前）里找方括号包裹的进程号。
	postgresLogBracketPIDPattern = regexp.MustCompile(`\[(\d{1,7})\]`)
	postgresLogPIDFieldPattern   = regexp.MustCompile(`(?i)\bpid\s*[=:]?\s*(\d{1,7})\b`)
	postgresLogProcessTextRegexp = regexp.MustCompile(`(?i)\bprocess\s+(\d{1,7})\b`)
	postgresLogLevelMarker       = regexp.MustCompile(`(?i)\b(?:LOG|ERROR|FATAL|PANIC|WARNING|NOTICE|INFO|DEBUG[1-5]?|DETAIL|STATEMENT|HINT|CONTEXT):`)
	postgresSessionTimePattern   = regexp.MustCompile(`(?i)session time:\s*(\d+):(\d{2}):(\d{2})(?:\.(\d+))?`)
)

// 解析来源标签，便于测试与审计说明 pid 是怎么来的。
const (
	PostgresLogPIDSourcePrefix = "prefix"
	PostgresLogPIDSourceField  = "pid_field"
	PostgresLogPIDSourceText   = "process_text"
)

// ParsePostgresLogPID 从一条 RDS 错误日志内容的首行宽容解析后端进程号。
// 真实 log_line_prefix 因实例参数而异，本函数只接受三类明确形态，不猜测裸数字；
// 解析不到时返回 ok=false，调用方记 limitation，绝不凭空关联 pid。
func ParsePostgresLogPID(content string) (pid int32, source string, ok bool) {
	line := strings.TrimSpace(content)
	if idx := strings.IndexByte(line, '\n'); idx >= 0 {
		line = line[:idx]
	}
	if line == "" {
		return 0, "", false
	}
	head := line
	if loc := postgresLogLevelMarker.FindStringIndex(line); loc != nil {
		head = line[:loc[0]]
	}
	if len(head) > 240 {
		head = head[:240]
	}
	if m := postgresLogBracketPIDPattern.FindStringSubmatch(head); m != nil {
		if v, valid := validBackendPID(m[1]); valid {
			return v, PostgresLogPIDSourcePrefix, true
		}
	}
	if m := postgresLogPIDFieldPattern.FindStringSubmatch(head); m != nil {
		if v, valid := validBackendPID(m[1]); valid {
			return v, PostgresLogPIDSourceField, true
		}
	}
	if m := postgresLogProcessTextRegexp.FindStringSubmatch(line); m != nil {
		if v, valid := validBackendPID(m[1]); valid {
			return v, PostgresLogPIDSourceText, true
		}
	}
	return 0, "", false
}

func validBackendPID(raw string) (int32, bool) {
	parsed, err := strconv.ParseInt(raw, 10, 32)
	if err != nil || parsed <= 0 || parsed > postgresMaxBackendPID {
		return 0, false
	}
	return int32(parsed), true
}

// ClassifySessionEnd 按固定规则对一条已脱敏错误日志首行判定“会话/事务如何结束”。
// 返回空串表示该条目不描述会话结束。
func ClassifySessionEnd(summary string) string {
	text := strings.ToLower(summary)
	switch {
	case strings.Contains(text, "idle-in-transaction") && (strings.Contains(text, "timeout") || strings.Contains(text, "terminating")):
		return SessionEndIdleInTxTimeout
	case strings.Contains(text, "idle-session timeout"):
		return SessionEndIdleSessionTO
	case strings.Contains(text, "unexpected eof on client connection with an open transaction"):
		return SessionEndClientEOFOpenTx
	case strings.Contains(text, "terminating connection due to administrator command"):
		return SessionEndAdminTerminate
	case strings.Contains(text, "connection reset by peer") ||
		strings.Contains(text, "unexpected eof on client connection") ||
		strings.Contains(text, "could not receive data from client") ||
		strings.Contains(text, "could not send data to client") ||
		strings.Contains(text, "broken pipe"):
		return SessionEndConnectionReset
	case strings.Contains(text, "disconnection: session time"):
		return SessionEndDisconnection
	}
	return ""
}

// sessionEndPriority 越小越能说明“结束方式”；disconnection 只提供时长与兜底。
func sessionEndPriority(class string) int {
	switch class {
	case SessionEndIdleInTxTimeout, SessionEndIdleSessionTO, SessionEndAdminTerminate:
		return 0
	case SessionEndClientEOFOpenTx:
		return 1
	case SessionEndConnectionReset:
		return 2
	case SessionEndDisconnection:
		return 3
	default:
		return 4
	}
}

// ParseSessionTimeSeconds 解析 `disconnection: session time: H:MM:SS.mmm` 的会话时长（秒，向下取整）。
func ParseSessionTimeSeconds(summary string) (int64, bool) {
	m := postgresSessionTimePattern.FindStringSubmatch(summary)
	if m == nil {
		return 0, false
	}
	hours, err1 := strconv.ParseInt(m[1], 10, 64)
	minutes, err2 := strconv.ParseInt(m[2], 10, 64)
	seconds, err3 := strconv.ParseInt(m[3], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || minutes > 59 || seconds > 59 {
		return 0, false
	}
	return hours*3600 + minutes*60 + seconds, true
}

// ParsePostgresLogTimeUnix 解析 RDS 错误日志时间（文档为 UTC），兼容 `+0000` 紧凑偏移。
func ParsePostgresLogTimeUnix(value string) (int64, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	for _, layout := range []string{"2006-01-02T15:04:05-0700", "2006-01-02 15:04:05-0700", "2006-01-02 15:04:05.999999999-0700"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.Unix(), true
		}
	}
	return ParsePostgresSampleTimeUnix(value)
}

// PostgresErrorLogTimeRange 返回错误日志条目实际覆盖的最早/最晚时间（Unix 秒）。
func PostgresErrorLogTimeRange(entries []PostgresErrorLogEntry) (start, end int64, ok bool) {
	for _, entry := range entries {
		ts, valid := ParsePostgresLogTimeUnix(entry.Time)
		if !valid {
			continue
		}
		if !ok || ts < start {
			start = ts
		}
		if !ok || ts > end {
			end = ts
		}
		ok = true
	}
	return start, end, ok
}

// DeriveSessionEndEvents 为生命周期 Top N pid 派生结束方式事件。
// lifecycles 需按诊断优先级排序（BuildPostgresSessionLifecycles 的输出顺序）；
// 日志早于 pid 首次出现（事务开始/首个采样）的条目视为 pid 复用，不归属。
func DeriveSessionEndEvents(lifecycles []PostgresSessionLifecycle, logs []PostgresErrorLogEntry, topN int) []PostgresSessionEndEvent {
	if len(lifecycles) == 0 || len(logs) == 0 {
		return nil
	}
	if topN <= 0 || topN > len(lifecycles) {
		topN = len(lifecycles)
	}
	byPID := map[int32][]PostgresErrorLogEntry{}
	for _, entry := range logs {
		if entry.Pid > 0 {
			byPID[entry.Pid] = append(byPID[entry.Pid], entry)
		}
	}
	out := make([]PostgresSessionEndEvent, 0, topN)
	for _, lifecycle := range lifecycles[:topN] {
		entries := byPID[lifecycle.SessionID]
		if len(entries) == 0 {
			continue
		}
		earliest := lifecycleEarliestUnix(lifecycle)
		if event, ok := buildSessionEndEvent(lifecycle.SessionID, entries, earliest); ok {
			out = append(out, event)
		}
	}
	return out
}

func lifecycleEarliestUnix(lifecycle PostgresSessionLifecycle) int64 {
	var earliest int64
	consider := func(raw string) {
		if ts, ok := ParsePostgresSampleTimeUnix(raw); ok && (earliest == 0 || ts < earliest) {
			earliest = ts
		}
	}
	consider(lifecycle.FirstSeen)
	for _, raw := range lifecycle.TransactionStartTimes {
		consider(raw)
	}
	return earliest
}

func buildSessionEndEvent(pid int32, entries []PostgresErrorLogEntry, earliest int64) (PostgresSessionEndEvent, bool) {
	type candidate struct {
		entry PostgresErrorLogEntry
		class string
		ts    int64
	}
	var candidates []candidate
	var duration int64
	var unknownFatal *PostgresErrorLogEntry
	for i := range entries {
		entry := entries[i]
		ts, hasTS := ParsePostgresLogTimeUnix(entry.Time)
		if hasTS && earliest > 0 && ts < earliest {
			continue
		}
		class := ClassifySessionEnd(entry.ContentSummary)
		if class == "" {
			level := strings.ToUpper(strings.TrimSpace(entry.Level))
			if (level == "FATAL" || level == "PANIC") && unknownFatal == nil {
				unknownFatal = &entries[i]
			}
			continue
		}
		if class == SessionEndDisconnection {
			if seconds, ok := ParseSessionTimeSeconds(entry.ContentSummary); ok && seconds > duration {
				duration = seconds
			}
		}
		candidates = append(candidates, candidate{entry: entry, class: class, ts: ts})
	}
	if len(candidates) == 0 {
		if unknownFatal == nil {
			return PostgresSessionEndEvent{}, false
		}
		return PostgresSessionEndEvent{
			PID: pid, EndClass: SessionEndUnknown, Time: unknownFatal.Time, Level: unknownFatal.Level,
			Summary: truncateEventSummary(unknownFatal.ContentSummary), MatchedEntries: 1,
			Source: SessionEndSourceErrorLogPID,
		}, true
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		pi, pj := sessionEndPriority(candidates[i].class), sessionEndPriority(candidates[j].class)
		if pi != pj {
			return pi < pj
		}
		return candidates[i].ts < candidates[j].ts
	})
	primary := candidates[0]
	return PostgresSessionEndEvent{
		PID: pid, EndClass: primary.class, Time: primary.entry.Time, Level: primary.entry.Level,
		SessionDurationSeconds: duration, Summary: truncateEventSummary(primary.entry.ContentSummary),
		MatchedEntries: len(candidates), Source: SessionEndSourceErrorLogPID,
	}, true
}

func truncateEventSummary(summary string) string {
	runes := []rune(strings.TrimSpace(summary))
	if len(runes) > 160 {
		return string(runes[:160])
	}
	return string(runes)
}
