package observability

import (
	"fmt"
	"sort"
	"strings"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	huawei "github.com/734965549/aiops/internal/observability/infrastructure/provider/huawei"
)

// 应用日志检索计划（证据完备性 design §6.4，P0-5）：围绕时间锚点取窗口、本地按最低级别过滤、
// 白名单关键字打标并优先排序。没有锚点/提示时退化为整窗口取最新的旧行为。
const (
	// applicationLogMaxQueries 限制单个后端一次采集的查询总数（候选服务 × 锚点窗口），防止放大查询量。
	applicationLogMaxQueries = 24
	// defaultApplicationLogAnchorWindow 是锚点窗口半宽的缺省值（秒）。
	defaultApplicationLogAnchorWindow = 120
	// maxApplicationLogWindows 是合并后保留的锚点窗口上限。
	maxApplicationLogWindows = 4
	// maxApplicationLogAnchors 是由会话派生的锚点上限（Top 会话 × 事务开启/idle 起点/末次观测）。
	maxApplicationLogAnchors = 8
	// applicationLogAnchorTopPIDs 是为多少个诊断优先级最高的会话派生锚点。
	applicationLogAnchorTopPIDs = 3
)

// buildApplicationLogWindows 把锚点展开为 [t-w, t+w] 窗口，裁剪到采集窗口、合并重叠并限量。
// 无锚点时返回单个整窗口。锚点顺序即优先级，限量时保留靠前的窗口。
func buildApplicationLogWindows(q aiapp.ApplicationLogCollectQuery) []aiapp.ApplicationLogWindow {
	return buildAnchorWindows(q.From, q.To, q.Anchors, q.AnchorWindowSeconds, maxApplicationLogWindows)
}

// buildAnchorWindows 是窗口构造的通用实现：日志与 trace（P1-4）共用同一锚点语义。
func buildAnchorWindows(queryFrom, queryTo int64, anchors []aiapp.ApplicationLogAnchor, halfSeconds int, maxWindows int) []aiapp.ApplicationLogWindow {
	if len(anchors) == 0 {
		return []aiapp.ApplicationLogWindow{{From: queryFrom, To: queryTo}}
	}
	half := int64(halfSeconds)
	if half <= 0 {
		half = defaultApplicationLogAnchorWindow
	}
	windows := make([]aiapp.ApplicationLogWindow, 0, len(anchors))
	for _, anchor := range anchors {
		from, to := anchor.Unix-half, anchor.Unix+half
		if from < queryFrom {
			from = queryFrom
		}
		if to > queryTo {
			to = queryTo
		}
		if to <= from {
			continue
		}
		windows = append(windows, aiapp.ApplicationLogWindow{From: from, To: to, Label: anchor.Label})
	}
	if len(windows) == 0 {
		return []aiapp.ApplicationLogWindow{{From: queryFrom, To: queryTo}}
	}
	merged := mergeApplicationLogWindows(windows)
	if maxWindows > 0 && len(merged) > maxWindows {
		merged = merged[:maxWindows]
	}
	return merged
}

// mergeApplicationLogWindows 合并重叠窗口，保留先出现的 Label；输出保持首次出现的优先级顺序。
// 合并是级联的：一个窗口桥接两个已合并窗口时必须吸收后者（如 [100-200],[300-400],[150-350]
// 应合并为一个窗口），否则乱序锚点会留下相互重叠的窗口，重复消耗查询预算。
func mergeApplicationLogWindows(windows []aiapp.ApplicationLogWindow) []aiapp.ApplicationLogWindow {
	out := make([]aiapp.ApplicationLogWindow, 0, len(windows))
	for _, window := range windows {
		merged := false
		for i := 0; i < len(out); i++ {
			if window.From <= out[i].To && window.To >= out[i].From {
				if window.From < out[i].From {
					out[i].From = window.From
				}
				if window.To > out[i].To {
					out[i].To = window.To
				}
				merged = true
				// 扩展后的窗口可能覆盖了后续已合并窗口：级联吸收，保持输出两两不重叠。
				for j := i + 1; j < len(out); {
					if out[i].To >= out[j].From && out[i].From <= out[j].To {
						if out[j].To > out[i].To {
							out[i].To = out[j].To
						}
						if out[j].From < out[i].From {
							out[i].From = out[j].From
						}
						out = append(out[:j], out[j+1:]...)
						continue
					}
					j++
				}
				break
			}
		}
		if !merged {
			out = append(out, window)
		}
	}
	return out
}

// prepareApplicationLogEntries 对采集到的条目做本地最低级别过滤、关键字打标与优先排序：
// 关键字命中者优先，其次级别更高者，同级保持后端返回顺序（最新优先）。
// 级别无法识别的条目（如 LTS 不返回级别）保守保留。返回被本地过滤掉的条数。
func prepareApplicationLogEntries(entries []aiapp.ApplicationLogEntry, minSeverity string, keywords []string) ([]aiapp.ApplicationLogEntry, int) {
	if minSeverity == "" && len(keywords) == 0 {
		return entries, 0
	}
	type keywordPair struct{ original, lowered string }
	pairs := make([]keywordPair, 0, len(keywords))
	for _, keyword := range keywords {
		if trimmed := strings.TrimSpace(keyword); trimmed != "" {
			pairs = append(pairs, keywordPair{original: trimmed, lowered: strings.ToLower(trimmed)})
		}
	}
	kept := make([]aiapp.ApplicationLogEntry, 0, len(entries))
	dropped := 0
	for _, entry := range entries {
		if minSeverity != "" && !obsdomain.SeverityAtLeast(entry.Severity, minSeverity) {
			dropped++
			continue
		}
		body := strings.ToLower(entry.BodySummary)
		for _, pair := range pairs {
			if strings.Contains(body, pair.lowered) {
				entry.MatchedKeyword = pair.original
				break
			}
		}
		kept = append(kept, entry)
	}
	sort.SliceStable(kept, func(i, j int) bool {
		hitI, hitJ := kept[i].MatchedKeyword != "", kept[j].MatchedKeyword != ""
		if hitI != hitJ {
			return hitI
		}
		return obsdomain.SeverityRank(kept[i].Severity) > obsdomain.SeverityRank(kept[j].Severity)
	})
	return kept, dropped
}

// logBackendNotConfigured 在发起查询前判断日志后端是否缺少必要配置。
// 目前只覆盖华为 LTS：ak_sk 账号在既未配置显式日志组/流、又显式设置
// lts_auto_discover=false 时，每次查询必然失败，不能把“未配置”伪装成“查询失败”
// 计入 collection_errors。默认启用自动发现时允许发起查询（由 LTS IAM 发现目标流）。
func logBackendNotConfigured(account obsdomain.AccountSnapshot) string {
	if account.Provider != "huawei_cloud" || account.AuthType != "ak_sk" {
		return ""
	}
	ltsCfg := huawei.ParseLTSConfig(account.ExtraConfig)
	if !ltsCfg.Configured() && !ltsCfg.AutoDiscoveryEnabled() {
		return evidence.LimitationLTSNotConfigured
	}
	return ""
}

// applicationLogSearchPlan 把场景提示与会话锚点合成应用日志检索计划；无提示时返回零值（旧行为）。
func applicationLogSearchPlan(out *aiapp.PostgresEvidenceResult, q aiapp.PostgresEvidenceQuery) (anchors []aiapp.ApplicationLogAnchor, hints aiapp.ApplicationLogSearchHints) {
	if q.AppLogHints == nil {
		return nil, aiapp.ApplicationLogSearchHints{}
	}
	hints = *q.AppLogHints
	return applicationLogAnchors(out), hints
}

// applicationLogAnchors 为 Top 会话生成时间锚点：事务开启、进入 idle in transaction、最后一次观测。
// 完整客户端 IP 不参与；锚点只含时间与 pid 标签。
func applicationLogAnchors(out *aiapp.PostgresEvidenceResult) []aiapp.ApplicationLogAnchor {
	if out == nil || len(out.Sessions) == 0 {
		return nil
	}
	lifecycles, _ := evidence.BuildPostgresSessionLifecycles(out.Sessions, nil)
	anchors := []aiapp.ApplicationLogAnchor{}
	seen := map[int64]bool{}
	add := func(raw, label string) {
		if len(anchors) >= maxApplicationLogAnchors {
			return
		}
		ts, ok := evidence.ParsePostgresSampleTimeUnix(raw)
		if !ok || seen[ts] {
			return
		}
		seen[ts] = true
		anchors = append(anchors, aiapp.ApplicationLogAnchor{Unix: ts, Label: label})
	}
	for i, lifecycle := range lifecycles {
		if i >= applicationLogAnchorTopPIDs {
			break
		}
		pid := lifecycle.SessionID
		if len(lifecycle.TransactionStartTimes) > 0 {
			add(lifecycle.TransactionStartTimes[0], pidLabel(pid, "事务开启"))
		}
		for _, transition := range lifecycle.StateTransitions {
			if strings.EqualFold(strings.TrimSpace(transition.SessionStatus), "idle in transaction") && transition.StateChangeTime != "" {
				add(transition.StateChangeTime, pidLabel(pid, "进入 idle in transaction"))
				break
			}
		}
		add(lifecycle.LastSeen, pidLabel(pid, "窗口内最后一次观测"))
	}
	return anchors
}

func pidLabel(pid int32, what string) string {
	return fmt.Sprintf("pid %d %s", pid, what)
}
