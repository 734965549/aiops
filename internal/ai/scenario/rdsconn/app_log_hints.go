package rdsconn

import "github.com/734965549/aiops/internal/ai/evidence"

// 应用日志检索提示：连接使用率诊断关心连接池、连接异常、超时与重试信号。
// 关键字只用于排序与打标，不是过滤条件；未命中的 WARN+ 日志仍保留。
const (
	appLogAnchorWindowSeconds = 120
	appLogMinSeverity         = "WARN"
)

var appLogKeywords = []string{
	"connection", "connect", "pool", "hikari", "druid", "max_connections", "too many connections",
	"timeout", "timed out", "leak", "idle", "reset by peer", "broken pipe", "exception", "retry",
	"连接", "连接池", "超时", "重试", "泄漏",
}

// ApplicationLogSearchHints 返回连接使用率诊断的应用日志检索提示。
func ApplicationLogSearchHints() evidence.ApplicationLogSearchHints {
	return evidence.ApplicationLogSearchHints{
		MinSeverity:         appLogMinSeverity,
		Keywords:            append([]string(nil), appLogKeywords...),
		AnchorWindowSeconds: appLogAnchorWindowSeconds,
	}
}
