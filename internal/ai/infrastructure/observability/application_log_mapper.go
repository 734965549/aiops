package observability

import (
	"net"
	"strings"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
)

const applicationLogBodyMaxLen = 300

// mapApplicationLogEntry 把后端日志条目映射为脱敏证据条目。
// 与数据库日志同一口径：IPv4 掩码到 /24，正文截断 300 字符，原文不落库。
func mapApplicationLogEntry(entry obsdomain.LogEntry) aiapp.ApplicationLogEntry {
	return aiapp.ApplicationLogEntry{
		Timestamp:   time.Unix(entry.Timestamp, 0).UTC().Format(time.RFC3339),
		Severity:    strings.TrimSpace(entry.Level),
		Service:     strings.TrimSpace(entry.Service),
		TraceID:     strings.TrimSpace(entry.TraceID),
		BodySummary: sanitizeApplicationLogBody(entry.Message),
	}
}

// sanitizeApplicationLogBody 脱敏并截断日志正文。
// 平台无法对任意应用日志做语义级参数识别，泄漏面控制依靠
// IPv4 网段掩码 + 长度截断，与 postgres_db_log content_summary 同一风险口径。
func sanitizeApplicationLogBody(body string) string {
	text := strings.TrimSpace(body)
	text = postgresLogIPv4Pattern.ReplaceAllStringFunc(text, func(ip string) string {
		if parsed := net.ParseIP(ip); parsed == nil {
			return ip
		}
		return maskPostgresClientAddress(ip)
	})
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > applicationLogBodyMaxLen {
		text = text[:applicationLogBodyMaxLen]
	}
	return text
}
