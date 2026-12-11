package domain

import "strings"

// 日志级别排序（OpenTelemetry severity 的粗粒度归并）：数值越大越严重。
// 各后端大小写与别名不一（ERROR/error/Error、WARN/WARNING），统一经 SeverityRank 归并后比较。
const (
	SeverityRankUnknown = 0
	SeverityRankTrace   = 1
	SeverityRankDebug   = 2
	SeverityRankInfo    = 3
	SeverityRankWarn    = 4
	SeverityRankError   = 5
	SeverityRankFatal   = 6
)

// SeverityRank 返回日志级别文本的严重度排名；无法识别（含空值）返回 SeverityRankUnknown。
func SeverityRank(level string) int {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "trace", "verbose":
		return SeverityRankTrace
	case "debug":
		return SeverityRankDebug
	case "info", "information", "notice":
		return SeverityRankInfo
	case "warn", "warning":
		return SeverityRankWarn
	case "error", "err", "severe":
		return SeverityRankError
	case "fatal", "critical", "crit", "panic", "alert", "emergency", "emerg":
		return SeverityRankFatal
	}
	return SeverityRankUnknown
}

// SeverityAtLeast 判断 level 是否不低于 min。min 无法识别时视为不过滤；
// level 无法识别（如 LTS 不返回级别）时保守保留，不臆造级别。
func SeverityAtLeast(level, min string) bool {
	floor := SeverityRank(min)
	if floor == SeverityRankUnknown {
		return true
	}
	rank := SeverityRank(level)
	if rank == SeverityRankUnknown {
		return true
	}
	return rank >= floor
}

// severityVariants 是各级别常见的 severity_text 拼写（大小写变体），供服务端 IN 过滤使用。
var severityVariants = map[int][]string{
	SeverityRankTrace: {"TRACE", "trace", "Trace"},
	SeverityRankDebug: {"DEBUG", "debug", "Debug"},
	SeverityRankInfo:  {"INFO", "info", "Info", "NOTICE", "notice"},
	SeverityRankWarn:  {"WARN", "warn", "Warn", "WARNING", "warning", "Warning"},
	SeverityRankError: {"ERROR", "error", "Error", "ERR", "err"},
	SeverityRankFatal: {"FATAL", "fatal", "Fatal", "CRITICAL", "critical", "Critical", "PANIC", "panic"},
}

// SeverityTextsAtLeast 展开不低于 min 的全部 severity_text 拼写；min 无法识别返回 nil（不下推过滤）。
func SeverityTextsAtLeast(min string) []string {
	floor := SeverityRank(min)
	if floor == SeverityRankUnknown {
		return nil
	}
	out := []string{}
	for rank := floor; rank <= SeverityRankFatal; rank++ {
		out = append(out, severityVariants[rank]...)
	}
	return out
}
