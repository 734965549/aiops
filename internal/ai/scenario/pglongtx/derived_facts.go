package pglongtx

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// 确定性派生事实与推断（证据完备性 design §6.3，P0-4）。
//
// 输入全部来自已落库的 postgres_activity v2 生命周期，不调用模型也不访问外部系统；
// 所有时间结论都是“采样口径”：只能说明窗口内可见的状态，不代表窗口之前的行为。
const (
	// maxTimelineLifecycles 是为多少个诊断优先级最高的会话生成时间线事实。
	maxTimelineLifecycles = 2
	// firstStatementEpsilonSeconds 内的差值视为 query_start 与 xact_start 同一时刻。
	firstStatementEpsilonSeconds = 1
	// simultaneousStartWindowSeconds 是“同时开启簇”的时间窗口。
	simultaneousStartWindowSeconds = 5
	// durationCapMinSeconds 以下的短事务不参与时长上限推断。
	durationCapMinSeconds = 60
	// durationCapTolerance 是时长趋同判定的相对容差（±10%）。
	durationCapTolerance = 0.10
	maxClusterAnchors    = 4
)

// timelineFacts 生成事务时间线事实：事务内首条语句判断、进入 idle 的起点、越限轮次摘要。
func timelineFacts(activity *evidence.PostgresEvidenceResult) []engine.Fact {
	if activity == nil || len(activity.SessionLifecycles) == 0 {
		return nil
	}
	facts := make([]engine.Fact, 0, 5)
	for i, lifecycle := range activity.SessionLifecycles {
		if i >= maxTimelineLifecycles {
			break
		}
		if fact, ok := firstStatementFact(activity.EvidenceID, i, lifecycle); ok {
			facts = append(facts, fact)
		}
		if fact, ok := idleStartFact(activity.EvidenceID, i, lifecycle); ok {
			facts = append(facts, fact)
		}
	}
	if fact, ok := roundsFact(activity); ok {
		facts = append(facts, fact)
	}
	return facts
}

func isInTransactionStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "idle in transaction", "active", "idle in transaction (aborted)":
		return true
	}
	return false
}

// firstStatementFact 用该 pid 最早的事务内采样比较 query_start 与 xact_start：
// 两者几乎相同说明采样时事务内只出现过当前这一条语句；差值明显则事务内此前已有其他语句。
func firstStatementFact(evidenceID string, index int, lifecycle evidence.PostgresSessionLifecycle) (engine.Fact, bool) {
	for j, transition := range lifecycle.StateTransitions {
		if !isInTransactionStatus(transition.SessionStatus) || transition.TransactionStartTime == "" || transition.QueryStartTime == "" {
			continue
		}
		xactStart, ok1 := evidence.ParsePostgresSampleTimeUnix(transition.TransactionStartTime)
		queryStart, ok2 := evidence.ParsePostgresSampleTimeUnix(transition.QueryStartTime)
		if !ok1 || !ok2 || queryStart < xactStart {
			return engine.Fact{}, false
		}
		gap := queryStart - xactStart
		var statement string
		if gap <= firstStatementEpsilonSeconds {
			statement = fmt.Sprintf("会话 %d 在最早的事务内采样（%s，状态 %s）中 query_start 与 xact_start 仅相差 %d 秒：采样时事务内只出现过当前这一条语句；这是采样口径，不代表窗口之前的行为",
				lifecycle.SessionID, transition.SampleTime, transition.SessionStatus, gap)
		} else {
			statement = fmt.Sprintf("会话 %d 在最早的事务内采样（%s，状态 %s）中 query_start 比 xact_start 晚 %d 秒：事务内此前已执行过其他语句，当前语句不是事务首条；这是采样口径",
				lifecycle.SessionID, transition.SampleTime, transition.SessionStatus, gap)
		}
		return engine.Fact{
			Kind: "postgres_transaction_timeline", Statement: statement, EvidenceIDs: []string{evidenceID},
			Pointer: fmt.Sprintf("/session_lifecycles/%d/state_transitions/%d/query_start_time", index, j),
		}, true
	}
	return engine.Fact{}, false
}

// idleStartFact 回答“事务何时进入 idle in transaction”：取 state_change 作为起点。
func idleStartFact(evidenceID string, index int, lifecycle evidence.PostgresSessionLifecycle) (engine.Fact, bool) {
	for j, transition := range lifecycle.StateTransitions {
		if !strings.EqualFold(strings.TrimSpace(transition.SessionStatus), "idle in transaction") || transition.StateChangeTime == "" {
			continue
		}
		statement := fmt.Sprintf("会话 %d 自 %s（state_change）起处于 idle in transaction：此后事务内没有新语句，直到窗口内最后一次观测", lifecycle.SessionID, transition.StateChangeTime)
		if transition.TransactionStartTime != "" {
			statement += fmt.Sprintf("；事务开始于 %s", transition.TransactionStartTime)
		}
		if lifecycle.MaxTransactionExecutionTime > 0 {
			statement += fmt.Sprintf("，窗口内最长持续 %d 秒", lifecycle.MaxTransactionExecutionTime)
		}
		return engine.Fact{
			Kind: "postgres_transaction_timeline", Statement: statement, EvidenceIDs: []string{evidenceID},
			Pointer: fmt.Sprintf("/session_lifecycles/%d/state_transitions/%d/state_change_time", index, j),
		}, true
	}
	return engine.Fact{}, false
}

// roundsFact 汇总指标越限轮次，避免只看最后一轮。单轮不生成（没有跨轮信息量）。
func roundsFact(activity *evidence.PostgresEvidenceResult) (engine.Fact, bool) {
	if len(activity.SessionRounds) < 2 {
		return engine.Fact{}, false
	}
	parts := make([]string, 0, len(activity.SessionRounds))
	for _, round := range activity.SessionRounds {
		window := ""
		if round.WindowStart > 0 && round.WindowEnd > 0 {
			window = fmt.Sprintf("（%s ~ %s）", formatUTC(round.WindowStart), formatUTC(round.WindowEnd))
		}
		parts = append(parts, fmt.Sprintf("%s%s含 %d 个会话", round.RoundID, window, round.LifecycleCount))
	}
	return engine.Fact{
		Kind:        "postgres_transaction_timeline",
		Statement:   fmt.Sprintf("指标共越限 %d 轮：%s；各轮会话分别留证，不以最后一轮代表全部", len(activity.SessionRounds), strings.Join(parts, "；")),
		EvidenceIDs: []string{activity.EvidenceID},
		Pointer:     "/session_rounds/0",
	}, true
}

func formatUTC(unix int64) string {
	return time.Unix(unix, 0).UTC().Format("2006-01-02 15:04:05 UTC")
}

type pidStart struct {
	index int
	pid   int32
	start int64
}

// derivedInferences 产出两类数据驱动推断：同时开启簇、时长上限。
// 它们是时间模式观察，只给出待验证的方向，不确认触发源或具体上限来源。
func derivedInferences(activity *evidence.PostgresEvidenceResult) []Inference {
	if activity == nil || len(activity.SessionLifecycles) < 2 || activity.EvidenceID == "" {
		return nil
	}
	out := []Inference{}
	if inference, ok := simultaneousStartInference(activity); ok {
		out = append(out, inference)
	}
	if inference, ok := durationCapInference(activity); ok {
		out = append(out, inference)
	}
	return out
}

func lifecycleTransactionStart(lifecycle evidence.PostgresSessionLifecycle) (int64, string, bool) {
	if len(lifecycle.TransactionStartTimes) > 0 {
		if ts, ok := evidence.ParsePostgresSampleTimeUnix(lifecycle.TransactionStartTimes[0]); ok {
			return ts, "transaction_start_times/0", true
		}
	}
	return 0, "", false
}

func simultaneousStartInference(activity *evidence.PostgresEvidenceResult) (Inference, bool) {
	starts := []pidStart{}
	pointers := map[int]string{}
	for i, lifecycle := range activity.SessionLifecycles {
		if ts, field, ok := lifecycleTransactionStart(lifecycle); ok {
			starts = append(starts, pidStart{index: i, pid: lifecycle.SessionID, start: ts})
			pointers[i] = fmt.Sprintf("/session_lifecycles/%d/%s", i, field)
		}
	}
	if len(starts) < 2 {
		return Inference{}, false
	}
	sort.SliceStable(starts, func(a, b int) bool { return starts[a].start < starts[b].start })
	bestLo, bestHi := 0, 0
	for lo := 0; lo < len(starts); lo++ {
		hi := lo
		for hi+1 < len(starts) && starts[hi+1].start-starts[lo].start <= simultaneousStartWindowSeconds {
			hi++
		}
		if hi-lo > bestHi-bestLo {
			bestLo, bestHi = lo, hi
		}
	}
	size := bestHi - bestLo + 1
	if size < 2 {
		return Inference{}, false
	}
	cluster := starts[bestLo : bestHi+1]
	pids := make([]string, 0, len(cluster))
	anchors := make([]InferenceAnchor, 0, maxClusterAnchors)
	for _, item := range cluster {
		pids = append(pids, fmt.Sprintf("%d", item.pid))
		if len(anchors) < maxClusterAnchors {
			anchors = append(anchors, InferenceAnchor{EvidenceID: activity.EvidenceID, Pointer: pointers[item.index]})
		}
	}
	confidence := "low"
	if size >= 3 {
		confidence = "medium"
	}
	return Inference{
		Statement: fmt.Sprintf("%d 个会话（%s）在 %d 秒内先后开启事务（%s ~ %s）：开启时间高度集中，提示可能由同一调度、批处理或重试触发；这只是时间关联，触发源待验证",
			size, strings.Join(pids, "、"), cluster[len(cluster)-1].start-cluster[0].start, formatUTC(cluster[0].start), formatUTC(cluster[len(cluster)-1].start)),
		Confidence: confidence,
		Anchors:    anchors,
	}, true
}

type endedDuration struct {
	index   int
	pid     int32
	seconds int32
	rounds  []string
}

func durationCapInference(activity *evidence.PostgresEvidenceResult) (Inference, bool) {
	ended := []endedDuration{}
	for i, lifecycle := range activity.SessionLifecycles {
		// 窗口内最后一次观测已不在事务内才算“已结束”；仍在事务内的时长只是未结束的下界。
		if lifecycle.LastSample.TransactionExecutionTime != 0 || lifecycle.MaxTransactionExecutionTime < durationCapMinSeconds {
			continue
		}
		ended = append(ended, endedDuration{index: i, pid: lifecycle.SessionID, seconds: lifecycle.MaxTransactionExecutionTime, rounds: lifecycle.RoundIDs})
	}
	if len(ended) < 2 {
		return Inference{}, false
	}
	sort.SliceStable(ended, func(a, b int) bool { return ended[a].seconds < ended[b].seconds })
	bestLo, bestHi := 0, 0
	for lo := 0; lo < len(ended); lo++ {
		hi := lo
		for hi+1 < len(ended) && float64(ended[hi+1].seconds) <= float64(ended[lo].seconds)*(1+2*durationCapTolerance) {
			hi++
		}
		if hi-lo > bestHi-bestLo {
			bestLo, bestHi = lo, hi
		}
	}
	cluster := ended[bestLo : bestHi+1]
	if len(cluster) < 2 || (len(cluster) < 3 && distinctRounds(cluster) < 2) {
		return Inference{}, false
	}
	pids := make([]string, 0, len(cluster))
	anchors := make([]InferenceAnchor, 0, maxClusterAnchors)
	for _, item := range cluster {
		pids = append(pids, fmt.Sprintf("%d", item.pid))
		if len(anchors) < maxClusterAnchors {
			anchors = append(anchors, InferenceAnchor{EvidenceID: activity.EvidenceID, Pointer: fmt.Sprintf("/session_lifecycles/%d/max_transaction_execution_time", item.index)})
		}
	}
	confidence := "low"
	if len(cluster) >= 3 {
		confidence = "medium"
	}
	return Inference{
		Statement: fmt.Sprintf("%d 个已结束的长事务（会话 %s）最长持续时间集中在 %d ~ %d 秒（采样口径下界）：时长趋同提示存在统一上限，例如客户端超时、连接寿命或任务超时；上限来源待验证",
			len(cluster), strings.Join(pids, "、"), cluster[0].seconds, cluster[len(cluster)-1].seconds),
		Confidence: confidence,
		Anchors:    anchors,
	}, true
}

func distinctRounds(items []endedDuration) int {
	seen := map[string]struct{}{}
	for _, item := range items {
		for _, round := range item.rounds {
			seen[round] = struct{}{}
		}
	}
	return len(seen)
}
