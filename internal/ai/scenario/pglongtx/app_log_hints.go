package pglongtx

import "github.com/734965549/aiops/internal/ai/evidence"

// 应用日志检索提示（证据完备性 design §6.4/§7，P0-5）。
//
// 场景知识归场景包：长事务诊断关心的是事务开启/空闲/结束时刻附近的异常级别日志，
// 并优先展示与事务、连接池、超时相关的条目。采集器只按提示执行，保持场景无关。
const (
	// appLogAnchorWindowSeconds 是每个时间锚点前后各取的窗口半宽。
	appLogAnchorWindowSeconds = 120
	// appLogMinSeverity 排除 INFO 噪声：整窗口取最新 N 条会被常规日志淹没关键信号。
	appLogMinSeverity = "WARN"
)

// appLogKeywords 是关键字白名单（小写子串匹配）。关键字只用于排序与打标，
// 不是过滤条件：命中者优先进入证据，未命中的 WARN+ 日志仍保留。
var appLogKeywords = []string{
	"transaction", "rollback", "commit", "timeout", "timed out", "connection", "connect", "pool", "hikari", "druid",
	"deadlock", "lock wait", "idle", "leak", "reset by peer", "broken pipe", "exception",
	"事务", "超时", "连接", "死锁",
}

// ApplicationLogSearchHints 返回长事务诊断的应用日志检索提示。每次返回新切片，调用方可安全持有。
func ApplicationLogSearchHints() evidence.ApplicationLogSearchHints {
	return evidence.ApplicationLogSearchHints{
		MinSeverity:         appLogMinSeverity,
		Keywords:            append([]string(nil), appLogKeywords...),
		AnchorWindowSeconds: appLogAnchorWindowSeconds,
	}
}
