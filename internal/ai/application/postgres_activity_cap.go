package application

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"

	aievidence "github.com/734965549/aiops/internal/ai/evidence"
)

// capPostgresEvidenceBytes 裁剪 ai.postgres_activity.v2。
// 顺序契约：先压缩同一 pid 的时间线细节，再按轮次均衡淘汰低优先级 pid；
// 第一/最后完整采样行始终保留，Top SQL 与等待事件不在此串行牺牲（它们是独立快照）。
func capPostgresEvidenceBytes(evidence *PostgresEvidenceResult, maxBytes int) (*PostgresEvidenceResult, error) {
	if evidence == nil {
		return nil, nil
	}
	if maxBytes <= 0 {
		maxBytes = maxEvidencePayloadBytes
	}
	raw, err := json.Marshal(evidence)
	if err != nil {
		return nil, err
	}
	if len(raw) <= maxBytes {
		return evidence, nil
	}
	trimmed := clonePostgresEvidence(evidence)
	trimmed.Truncated = true
	trimmed.Reason = "truncated"
	for _, detailLimit := range []int{8, 4, 2, 1, 0} {
		compressPostgresLifecycleDetails(trimmed.SessionLifecycles, detailLimit)
		fits, err := postgresEvidenceFits(trimmed, maxBytes)
		if err != nil {
			return nil, err
		}
		if fits {
			updatePostgresSessionRoundRetainedCounts(trimmed)
			return trimmed, nil
		}
	}
	for {
		fits, err := postgresEvidenceFits(trimmed, maxBytes)
		if err != nil {
			return nil, err
		}
		if fits {
			updatePostgresSessionRoundRetainedCounts(trimmed)
			return trimmed, nil
		}
		if len(trimmed.SessionLifecycles) == 0 {
			return nil, errors.New("postgres evidence metadata exceeds payload limit")
		}
		if !dropPostgresLifecycleRoundBalanced(trimmed) {
			return nil, errors.New("postgres evidence has no lifecycle left to trim")
		}
		updatePostgresSessionRoundRetainedCounts(trimmed)
	}
}

func postgresEvidenceFits(evidence *PostgresEvidenceResult, maxBytes int) (bool, error) {
	raw, err := json.Marshal(evidence)
	if err != nil {
		return false, err
	}
	return len(raw) <= maxBytes, nil
}

// compressPostgresLifecycleDetails 逐步压缩序列与转移记录。保留首尾是为了同时留下
// 最早采样/事务起点与结束前沿；第一/最后完整行不参与压缩。
func compressPostgresLifecycleDetails(lifecycles []PostgresSessionLifecycle, detailLimit int) {
	for i := range lifecycles {
		lifecycle := &lifecycles[i]
		before := len(lifecycle.TransactionStartTimes) + len(lifecycle.QueryStartTimes) + len(lifecycle.StateChangeTimes) +
			len(lifecycle.QueryIDs) + len(lifecycle.SQLSummaries) + len(lifecycle.StateTransitions)
		lifecycle.TransactionStartTimes = capFirstLastValues(lifecycle.TransactionStartTimes, detailLimit)
		lifecycle.QueryStartTimes = capFirstLastValues(lifecycle.QueryStartTimes, detailLimit)
		lifecycle.StateChangeTimes = capFirstLastValues(lifecycle.StateChangeTimes, detailLimit)
		lifecycle.QueryIDs = capFirstLastValues(lifecycle.QueryIDs, detailLimit)
		lifecycle.SQLSummaries = capFirstLastValues(lifecycle.SQLSummaries, detailLimit)
		transitionLimit := detailLimit
		if transitionLimit < 1 && len(lifecycle.StateTransitions) > 0 {
			// 状态转移是分类锚点；即使其他明细序列已压缩为空，也必须为每个保留的
			// pid 留下诊断优先级最高的一条。进一步缩小只能靠整 pid 的轮次均衡淘汰。
			transitionLimit = 1
		}
		lifecycle.StateTransitions = capPostgresDiagnosticStateTransitions(lifecycle.StateTransitions, transitionLimit)
		summaryLimit := 0
		switch {
		case detailLimit >= 8:
			summaryLimit = 300
		case detailLimit >= 4:
			summaryLimit = 160
		case detailLimit >= 1:
			summaryLimit = 96
		}
		for j, summary := range lifecycle.SQLSummaries {
			if truncated := truncateRunes(summary, summaryLimit); truncated != summary {
				lifecycle.SQLSummaries[j] = truncated
				lifecycle.DetailsTruncated = true
			}
		}
		after := len(lifecycle.TransactionStartTimes) + len(lifecycle.QueryStartTimes) + len(lifecycle.StateChangeTimes) +
			len(lifecycle.QueryIDs) + len(lifecycle.SQLSummaries) + len(lifecycle.StateTransitions)
		if after < before {
			lifecycle.DetailsTruncated = true
		}
	}
}

// capPostgresDiagnosticStateTransitions 压缩状态转移时优先保留诊断关键状态。
// 首尾完整采样行已单独保留窗口边界；这里的有限名额必须先留给锁等待与
// 事务时长最大的转移，否则“事务在窗口内结束”的 active/idle-in-transaction
// 状态会被首尾非事务转移挤掉，导致裁剪本身改变根因分类。输出恢复原时间顺序。
func capPostgresDiagnosticStateTransitions(values []PostgresSessionStateTransition, limit int) []PostgresSessionStateTransition {
	if len(values) <= limit {
		return values
	}
	if limit <= 0 {
		return nil
	}
	type indexedTransition struct {
		index      int
		transition PostgresSessionStateTransition
	}
	ordered := make([]indexedTransition, len(values))
	for i, transition := range values {
		ordered[i] = indexedTransition{index: i, transition: transition}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		left, right := ordered[i].transition, ordered[j].transition
		leftRank, rightRank := postgresStateTransitionDiagnosticRank(left), postgresStateTransitionDiagnosticRank(right)
		if leftRank != rightRank {
			return leftRank > rightRank
		}
		if left.TransactionExecutionTime != right.TransactionExecutionTime {
			return left.TransactionExecutionTime > right.TransactionExecutionTime
		}
		return ordered[i].index < ordered[j].index
	})
	chosen := append([]indexedTransition(nil), ordered[:limit]...)
	sort.SliceStable(chosen, func(i, j int) bool { return chosen[i].index < chosen[j].index })
	out := make([]PostgresSessionStateTransition, 0, limit)
	for _, item := range chosen {
		out = append(out, item.transition)
	}
	return out
}

// postgresStateTransitionDiagnosticRank 与 ClassificationOccurrences 的代表状态
// 优先级保持一致。只有能派生 blocked/blocking edge 的有效阻塞 PID 才让锁等待
// 覆盖其他分类；单纯 Lock 等待/畸形值是重要不确定性，但不能把有直接证据的
// idle-in-transaction 或 active 长事务状态从最后一个压缩名额中挤掉。
func postgresStateTransitionDiagnosticRank(transition PostgresSessionStateTransition) int {
	blockedPIDs, blockedValid := aievidence.ParsePostgresBlockingPIDs(transition.BlockedProcessID)
	if len(blockedPIDs) > 0 {
		return 4
	}
	lockSignal := strings.EqualFold(strings.TrimSpace(transition.WaitEventType), "Lock") || !blockedValid
	hasDuration := transition.TransactionExecutionTime > 0
	status := strings.TrimSpace(transition.SessionStatus)
	if hasDuration && strings.EqualFold(status, "idle in transaction") {
		return 3
	}
	if hasDuration && strings.EqualFold(status, "active") && !lockSignal {
		return 2
	}
	if lockSignal {
		return 1
	}
	return 0
}

func capFirstLastValues[T any](values []T, limit int) []T {
	if len(values) <= limit {
		return values
	}
	if limit <= 0 {
		return nil
	}
	if limit == 1 {
		return values[:1]
	}
	head := (limit + 1) / 2
	tail := limit - head
	out := make([]T, 0, limit)
	out = append(out, values[:head]...)
	out = append(out, values[len(values)-tail:]...)
	return out
}

// dropPostgresLifecycleRoundBalanced 每次从当前保留数最多的轮次删除该轮最低优先级 pid。
// 跨轮生命周期计入其覆盖的每个轮次；生命周期已按诊断优先级排序，组内尾部即低优先级。
func dropPostgresLifecycleRoundBalanced(evidence *PostgresEvidenceResult) bool {
	if evidence == nil || len(evidence.SessionLifecycles) == 0 {
		return false
	}
	groups := map[string][]int{}
	keys := []string{}
	seenKey := map[string]bool{}
	roundOrder := make(map[string]int, len(evidence.SessionRounds))
	for i, round := range evidence.SessionRounds {
		roundOrder[round.RoundID] = i
	}
	for i, lifecycle := range evidence.SessionLifecycles {
		if len(lifecycle.RoundIDs) == 0 {
			if !seenKey["unassigned"] {
				keys = append(keys, "unassigned")
				seenKey["unassigned"] = true
			}
			groups["unassigned"] = append(groups["unassigned"], i)
			continue
		}
		seenInLifecycle := map[string]bool{}
		for _, roundID := range lifecycle.RoundIDs {
			if roundID == "" || seenInLifecycle[roundID] {
				continue
			}
			seenInLifecycle[roundID] = true
			if !seenKey[roundID] {
				keys = append(keys, roundID)
				seenKey[roundID] = true
			}
			groups[roundID] = append(groups[roundID], i)
		}
	}
	sort.SliceStable(keys, func(i, j int) bool {
		left, leftOK := roundOrder[keys[i]]
		right, rightOK := roundOrder[keys[j]]
		if leftOK != rightOK {
			return leftOK
		}
		if leftOK && rightOK && left != right {
			return left < right
		}
		return keys[i] < keys[j]
	})
	selected := ""
	selectedCount := -1
	for _, key := range keys {
		if len(groups[key]) > selectedCount {
			selected = key
			selectedCount = len(groups[key])
		}
	}
	indices := groups[selected]
	if len(indices) == 0 {
		return false
	}
	dropIndex := indices[len(indices)-1]
	evidence.SessionLifecycles = append(evidence.SessionLifecycles[:dropIndex], evidence.SessionLifecycles[dropIndex+1:]...)
	return true
}

func updatePostgresSessionRoundRetainedCounts(evidence *PostgresEvidenceResult) {
	if evidence == nil {
		return
	}
	evidence.RetainedCount = len(evidence.SessionLifecycles)
	roundIndex := make(map[string]int, len(evidence.SessionRounds))
	for i := range evidence.SessionRounds {
		evidence.SessionRounds[i].RetainedLifecycleCount = 0
		roundIndex[evidence.SessionRounds[i].RoundID] = i
	}
	for _, lifecycle := range evidence.SessionLifecycles {
		seen := map[string]struct{}{}
		for _, roundID := range lifecycle.RoundIDs {
			if _, duplicate := seen[roundID]; duplicate {
				continue
			}
			seen[roundID] = struct{}{}
			if index, ok := roundIndex[roundID]; ok {
				evidence.SessionRounds[index].RetainedLifecycleCount++
			}
		}
	}
}
