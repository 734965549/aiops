package evidence

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

// PostgresSessionRound 描述一次指标越限轮次（或无法取得逐点指标时的证据窗口回退组）。
// 轮次只用于证据保留与诊断解释，不替代指标事实本身。
type PostgresSessionRound struct {
	RoundID                string `json:"round_id"`
	Source                 string `json:"source"`
	WindowStart            int64  `json:"window_start,omitempty"`
	WindowEnd              int64  `json:"window_end,omitempty"`
	LifecycleCount         int    `json:"lifecycle_count"`
	RetainedLifecycleCount int    `json:"retained_lifecycle_count"`
}

// PostgresSessionStateTransition 是同一 pid 状态关键字段发生变化时的压缩转移记录。
type PostgresSessionStateTransition struct {
	SampleTime               string `json:"sample_time,omitempty"`
	SessionStatus            string `json:"session_status,omitempty"`
	WaitEventType            string `json:"wait_event_type,omitempty"`
	WaitEventName            string `json:"wait_event_name,omitempty"`
	QueryID                  string `json:"query_id,omitempty"`
	StateChangeTime          string `json:"state_change_time,omitempty"`
	TransactionStartTime     string `json:"transaction_start_time,omitempty"`
	QueryStartTime           string `json:"query_start_time,omitempty"`
	TransactionExecutionTime int32  `json:"transaction_execution_time"`
	BlockedProcessID         string `json:"blocked_process_id,omitempty"`
}

// PostgresSessionLifecycle 是同一 pid 在证据窗口内的生命周期聚合。
// First/LastSample 保留完整脱敏行；序列与转移记录用于重建时间线。
type PostgresSessionLifecycle struct {
	SessionID                   int32                            `json:"session_id"`
	FirstSeen                   string                           `json:"first_seen,omitempty"`
	LastSeen                    string                           `json:"last_seen,omitempty"`
	SampleCount                 int                              `json:"sample_count"`
	TransactionStartTimes       []string                         `json:"transaction_start_times,omitempty"`
	QueryStartTimes             []string                         `json:"query_start_times,omitempty"`
	StateChangeTimes            []string                         `json:"state_change_times,omitempty"`
	MaxTransactionExecutionTime int32                            `json:"max_transaction_execution_time"`
	QueryIDs                    []string                         `json:"query_ids,omitempty"`
	SQLSummaries                []string                         `json:"sql_summaries,omitempty"`
	StateTransitions            []PostgresSessionStateTransition `json:"state_transitions,omitempty"`
	RoundIDs                    []string                         `json:"round_ids,omitempty"`
	HasLockWaitSignal           bool                             `json:"has_lock_wait_signal,omitempty"`
	DetailsTruncated            bool                             `json:"details_truncated,omitempty"`
	FirstSample                 PostgresSession                  `json:"first_sample"`
	LastSample                  PostgresSession                  `json:"last_sample"`
}

// PostgresTopSQLEvidenceResult 是维度独立的 Top SQL 快照（聚合后落库）。
type PostgresTopSQLEvidenceResult struct {
	Status             string           `json:"status"`
	Reason             string           `json:"reason,omitempty"`
	EvidenceID         string           `json:"evidence_id,omitempty"`
	SchemaVersion      string           `json:"schema_version,omitempty"`
	Provider           string           `json:"provider,omitempty"`
	TraceID            string           `json:"trace_id,omitempty"`
	ProjectID          string           `json:"project_id,omitempty"`
	ResourceID         string           `json:"resource_id,omitempty"`
	InstanceID         string           `json:"instance_id,omitempty"`
	WindowStart        int64            `json:"window_start,omitempty"`
	WindowEnd          int64            `json:"window_end,omitempty"`
	CollectedAt        int64            `json:"collected_at,omitempty"`
	SourceEvidenceID   string           `json:"source_evidence_id,omitempty"`
	CollectionSource   string           `json:"collection_source"`
	TotalCount         int32            `json:"total_count"`
	OriginalCount      int              `json:"original_count"`
	RetainedCount      int              `json:"retained_count"`
	Truncated          bool             `json:"truncated,omitempty"`
	SampleTimeTimezone string           `json:"sample_time_timezone,omitempty"`
	Limitations        []string         `json:"limitations,omitempty"`
	TopSQL             []PostgresTopSQL `json:"top_sql,omitempty"`
}

// PostgresWaitEventEvidenceResult 是维度独立的等待事件快照。
type PostgresWaitEventEvidenceResult struct {
	Status             string              `json:"status"`
	Reason             string              `json:"reason,omitempty"`
	EvidenceID         string              `json:"evidence_id,omitempty"`
	SchemaVersion      string              `json:"schema_version,omitempty"`
	Provider           string              `json:"provider,omitempty"`
	TraceID            string              `json:"trace_id,omitempty"`
	ProjectID          string              `json:"project_id,omitempty"`
	ResourceID         string              `json:"resource_id,omitempty"`
	InstanceID         string              `json:"instance_id,omitempty"`
	WindowStart        int64               `json:"window_start,omitempty"`
	WindowEnd          int64               `json:"window_end,omitempty"`
	CollectedAt        int64               `json:"collected_at,omitempty"`
	SourceEvidenceID   string              `json:"source_evidence_id,omitempty"`
	CollectionSource   string              `json:"collection_source"`
	TotalCount         int32               `json:"total_count"`
	OriginalCount      int                 `json:"original_count"`
	RetainedCount      int                 `json:"retained_count"`
	Truncated          bool                `json:"truncated,omitempty"`
	SampleTimeTimezone string              `json:"sample_time_timezone,omitempty"`
	Limitations        []string            `json:"limitations,omitempty"`
	WaitEvents         []PostgresWaitEvent `json:"wait_events,omitempty"`
}

type indexedPostgresSession struct {
	session PostgresSession
	index   int
}

type postgresTransactionInterval struct {
	start int64
	end   int64
}

// BuildPostgresSessionLifecycles 把历史会话采样行按 pid 聚合为生命周期视图。
// rows 可以任意顺序输入；输出按诊断优先级排序（锁信号、最大事务时长、最近采样、pid）。
func BuildPostgresSessionLifecycles(rows []PostgresSession, rounds []PostgresSessionRound) ([]PostgresSessionLifecycle, []PostgresSessionRound) {
	roundCopy := make([]PostgresSessionRound, len(rounds))
	copy(roundCopy, rounds)
	for i := range roundCopy {
		roundCopy[i].LifecycleCount = 0
		roundCopy[i].RetainedLifecycleCount = 0
	}
	groups := make(map[int32][]indexedPostgresSession)
	for i, row := range rows {
		groups[row.SessionID] = append(groups[row.SessionID], indexedPostgresSession{session: row, index: i})
	}
	roundOrder := make(map[string]int, len(roundCopy))
	for i, round := range roundCopy {
		if round.RoundID != "" {
			roundOrder[round.RoundID] = i
		}
	}
	lifecycles := make([]PostgresSessionLifecycle, 0, len(groups))
	for pid, group := range groups {
		sort.SliceStable(group, func(i, j int) bool {
			return postgresSessionSampleBefore(group[i].session, group[i].index, group[j].session, group[j].index)
		})
		lifecycle := PostgresSessionLifecycle{SessionID: pid, SampleCount: len(group)}
		roundHits := map[string]struct{}{}
		transactionIntervals := map[int64]postgresTransactionInterval{}
		firstSet := false
		var lastTransition *PostgresSessionStateTransition
		for _, item := range group {
			row := item.session
			if !firstSet {
				lifecycle.FirstSeen = row.SampleTime
				lifecycle.FirstSample = row
				firstSet = true
			}
			lifecycle.LastSeen = row.SampleTime
			lifecycle.LastSample = row
			if row.TransactionExecutionTime > lifecycle.MaxTransactionExecutionTime {
				lifecycle.MaxTransactionExecutionTime = row.TransactionExecutionTime
			}
			if PostgresSessionHasLockWait(row) {
				lifecycle.HasLockWaitSignal = true
			}
			lifecycle.TransactionStartTimes = appendUniqueNonEmptyString(lifecycle.TransactionStartTimes, row.TransactionStartTime)
			lifecycle.QueryStartTimes = appendUniqueNonEmptyString(lifecycle.QueryStartTimes, row.QueryStartTime)
			lifecycle.StateChangeTimes = appendUniqueNonEmptyString(lifecycle.StateChangeTimes, row.StateChangeTime)
			lifecycle.QueryIDs = appendUniqueNonEmptyString(lifecycle.QueryIDs, row.QueryID)
			lifecycle.SQLSummaries = appendUniqueNonEmptyString(lifecycle.SQLSummaries, row.SQLSummary)
			transition := postgresSessionTransition(row)
			if lastTransition == nil || !samePostgresSessionTransition(*lastTransition, transition) {
				lifecycle.StateTransitions = append(lifecycle.StateTransitions, transition)
				lastTransition = &lifecycle.StateTransitions[len(lifecycle.StateTransitions)-1]
			} else {
				// 同一状态/同一查询的重复采样压缩为一条转移；状态起点由 state_change_time
				// 保留，因此 sample_time 与事务时长推进到该状态的最后观测，避免
				// “窗口内已结束事务”只剩首次低水位时长而削弱分类锚点。
				lastTransition.SampleTime = transition.SampleTime
				if transition.TransactionExecutionTime > lastTransition.TransactionExecutionTime {
					lastTransition.TransactionExecutionTime = transition.TransactionExecutionTime
				}
			}
			if ts, ok := ParsePostgresSampleTimeUnix(row.SampleTime); ok {
				if interval, valid := postgresObservedTransactionInterval(row, ts); valid {
					existing := transactionIntervals[interval.start]
					if !validPostgresTransactionInterval(existing) || interval.end > existing.end {
						transactionIntervals[interval.start] = interval
					}
				}
				for _, round := range roundCopy {
					if round.RoundID == "" || ts < round.WindowStart || ts > round.WindowEnd {
						continue
					}
					roundHits[round.RoundID] = struct{}{}
				}
			}
		}
		// 轮次语义是“指标越限片段 × 事务存续区间”的交集。采样点可能刚好落在
		// 轮次之外（尤其分页截断/采样间隔较粗时），因此除样本点命中外，还用
		// transaction_start_time/transaction_execution_time 反推已观测事务区间做重叠判定。
		for _, interval := range transactionIntervals {
			for _, round := range roundCopy {
				if round.RoundID != "" && interval.start <= round.WindowEnd && interval.end >= round.WindowStart {
					roundHits[round.RoundID] = struct{}{}
				}
			}
		}
		if len(roundHits) > 0 {
			ordered := make([]string, 0, len(roundHits))
			for roundID := range roundHits {
				ordered = append(ordered, roundID)
			}
			sort.SliceStable(ordered, func(i, j int) bool {
				return roundOrder[ordered[i]] < roundOrder[ordered[j]]
			})
			lifecycle.RoundIDs = ordered
		}
		lifecycles = append(lifecycles, lifecycle)
	}
	SortPostgresSessionLifecycles(lifecycles)
	seenInRound := make(map[string]map[int32]struct{}, len(roundCopy))
	for _, lifecycle := range lifecycles {
		for _, roundID := range lifecycle.RoundIDs {
			roundIndex, ok := roundOrder[roundID]
			if !ok {
				continue
			}
			if seenInRound[roundID] == nil {
				seenInRound[roundID] = map[int32]struct{}{}
			}
			if _, exists := seenInRound[roundID][lifecycle.SessionID]; exists {
				continue
			}
			seenInRound[roundID][lifecycle.SessionID] = struct{}{}
			roundCopy[roundIndex].LifecycleCount++
			roundCopy[roundIndex].RetainedLifecycleCount++
		}
	}
	return lifecycles, roundCopy
}

// SortPostgresSessionLifecycles 使用诊断优先级排序，裁剪时尾部即最低优先级。
func SortPostgresSessionLifecycles(lifecycles []PostgresSessionLifecycle) {
	sort.SliceStable(lifecycles, func(i, j int) bool {
		left, right := lifecycles[i], lifecycles[j]
		if left.HasLockWaitSignal != right.HasLockWaitSignal {
			return left.HasLockWaitSignal
		}
		if left.MaxTransactionExecutionTime != right.MaxTransactionExecutionTime {
			return left.MaxTransactionExecutionTime > right.MaxTransactionExecutionTime
		}
		if left.LastSeen != right.LastSeen {
			leftTS, leftOK := ParsePostgresSampleTimeUnix(left.LastSeen)
			rightTS, rightOK := ParsePostgresSampleTimeUnix(right.LastSeen)
			if leftOK && rightOK && leftTS != rightTS {
				return leftTS > rightTS
			}
			if leftOK != rightOK {
				return leftOK
			}
			return left.LastSeen > right.LastSeen
		}
		return left.SessionID < right.SessionID
	})
}

// PostgresSessionSampleTimeRange 返回采样行实际覆盖的最早/最晚时间（Unix 秒）。
// 无法解析的行跳过；全部缺失时 ok=false。
func PostgresSessionSampleTimeRange(rows []PostgresSession) (start, end int64, ok bool) {
	for _, row := range rows {
		ts, valid := ParsePostgresSampleTimeUnix(row.SampleTime)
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

// ParsePostgresSampleTimeUnix 解析 RDS 采样时间。采集器成功取得实例 time_zone 时，
// 时间字段已规范化为带 offset 的 RFC3339；历史/降级 payload 中的无时区文本按 UTC 处理并显式留痕。
func ParsePostgresSampleTimeUnix(value string) (int64, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	layouts := []string{
		time.RFC3339Nano, time.RFC3339,
		"2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05",
		"2006-01-02T15:04:05.999999999", "2006-01-02T15:04:05",
	}
	for _, layout := range layouts {
		var parsed time.Time
		var err error
		if strings.HasPrefix(layout, "2006-01-02 ") {
			parsed, err = time.ParseInLocation(layout, value, time.UTC)
		} else {
			parsed, err = time.Parse(layout, value)
		}
		if err == nil {
			return parsed.Unix(), true
		}
	}
	return 0, false
}

func postgresObservedTransactionInterval(row PostgresSession, sampleTS int64) (postgresTransactionInterval, bool) {
	start := int64(0)
	if parsed, ok := ParsePostgresSampleTimeUnix(row.TransactionStartTime); ok {
		start = parsed
	} else if row.TransactionExecutionTime > 0 {
		start = sampleTS - int64(row.TransactionExecutionTime)
	}
	if start <= 0 || start > sampleTS {
		return postgresTransactionInterval{}, false
	}
	return postgresTransactionInterval{start: start, end: sampleTS}, true
}

func validPostgresTransactionInterval(interval postgresTransactionInterval) bool {
	return interval.start > 0 || interval.end > 0
}

func postgresSessionSampleBefore(left PostgresSession, leftIndex int, right PostgresSession, rightIndex int) bool {
	if left.SampleTime != right.SampleTime {
		leftTS, leftOK := ParsePostgresSampleTimeUnix(left.SampleTime)
		rightTS, rightOK := ParsePostgresSampleTimeUnix(right.SampleTime)
		if leftOK && rightOK && leftTS != rightTS {
			return leftTS < rightTS
		}
		if leftOK != rightOK {
			return leftOK
		}
		return left.SampleTime < right.SampleTime
	}
	return leftIndex < rightIndex
}

func postgresSessionTransition(row PostgresSession) PostgresSessionStateTransition {
	return PostgresSessionStateTransition{
		SampleTime: row.SampleTime, SessionStatus: row.SessionStatus,
		WaitEventType: row.WaitEventType, WaitEventName: row.WaitEventName,
		QueryID: row.QueryID, StateChangeTime: row.StateChangeTime,
		TransactionStartTime: row.TransactionStartTime, QueryStartTime: row.QueryStartTime,
		TransactionExecutionTime: row.TransactionExecutionTime,
		BlockedProcessID:         row.BlockedProcessID,
	}
}

func samePostgresSessionTransition(left, right PostgresSessionStateTransition) bool {
	left.TransactionExecutionTime = 0
	right.TransactionExecutionTime = 0
	left.SampleTime = ""
	right.SampleTime = ""
	return left == right
}

func appendUniqueNonEmptyString(values []string, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return values
	}
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

// PostgresSessionOccurrence 是分类使用的一个 pid 代表状态及其 payload 指针基址。
// v2 中它可能指向最新完整采样，也可能指向更能代表长事务状态的压缩转移记录。
type PostgresSessionOccurrence struct {
	Session     PostgresSession
	PointerBase string
}

// ClassificationOccurrences 返回“窗口内曾出现的长事务状态”视图。
// v1 每行本来就是采样点；v2 每个 pid 优先选择事务时长最大的状态转移，
// 避免事务在窗口内结束后被首/末非事务样本遮蔽。
func (r *PostgresEvidenceResult) ClassificationOccurrences() []PostgresSessionOccurrence {
	if r == nil {
		return nil
	}
	if len(r.SessionLifecycles) == 0 {
		out := make([]PostgresSessionOccurrence, 0, len(r.Sessions))
		for i, session := range r.Sessions {
			out = append(out, PostgresSessionOccurrence{Session: session, PointerBase: postgresSessionPointerBaseV1(i)})
		}
		return out
	}
	lockedPIDs := map[int32]bool{}
	if r.LockEvidence != nil && r.LockEvidence.Status == EvidenceStatusOK && r.LockEvidence.EvidenceID != "" {
		for _, edge := range r.LockEvidence.Edges {
			lockedPIDs[edge.Blocked.PID] = true
		}
	}
	out := make([]PostgresSessionOccurrence, 0, len(r.SessionLifecycles))
	for i, lifecycle := range r.SessionLifecycles {
		best := lifecycle.LastSample
		if best.SessionID == 0 && best.SampleTime == "" {
			best = lifecycle.FirstSample
		}
		base := postgresLifecyclePointerBase(i) + "/last_sample"
		lockEvidenceUsable := lockedPIDs[lifecycle.SessionID]
		bestRank := postgresDiagnosticSessionRank(best, lockEvidenceUsable)
		bestDuration := best.TransactionExecutionTime
		for j, transition := range lifecycle.StateTransitions {
			candidate := postgresSessionFromTransition(lifecycle, transition)
			candidateRank := postgresDiagnosticSessionRank(candidate, lockEvidenceUsable)
			if candidateRank < bestRank || (candidateRank == bestRank && transition.TransactionExecutionTime <= bestDuration) {
				continue
			}
			best = candidate
			bestRank = candidateRank
			bestDuration = transition.TransactionExecutionTime
			base = postgresLifecycleTransitionPointerBase(i, j)
		}
		out = append(out, PostgresSessionOccurrence{Session: best, PointerBase: base})
	}
	return out
}

// postgresDiagnosticSessionRank 选择与场景分类优先级一致的代表状态。
// 已留证锁边时锁等待优先；否则空闲长事务/活跃长 SQL 这些有直接证据的分类
// 不能被未留证锁信号覆盖。相同等级用事务时长表示强度。
func postgresDiagnosticSessionRank(session PostgresSession, lockEvidenceUsable bool) int {
	lockSignal := PostgresSessionHasLockWait(session)
	hasDuration := session.TransactionExecutionTime > 0
	if lockSignal && lockEvidenceUsable {
		return 4
	}
	if hasDuration && strings.EqualFold(strings.TrimSpace(session.SessionStatus), "idle in transaction") {
		return 3
	}
	if hasDuration && strings.EqualFold(strings.TrimSpace(session.SessionStatus), "active") && !lockSignal {
		return 2
	}
	if lockSignal {
		return 1
	}
	return 0
}

func postgresSessionFromTransition(lifecycle PostgresSessionLifecycle, transition PostgresSessionStateTransition) PostgresSession {
	base := lifecycle.LastSample
	if transition.QueryID != "" && transition.QueryID == lifecycle.FirstSample.QueryID {
		base = lifecycle.FirstSample
	} else if transition.QueryID != "" && transition.QueryID == lifecycle.LastSample.QueryID {
		base = lifecycle.LastSample
	} else if transition.QueryID != base.QueryID {
		// 转移记录说明 Query ID 已变化，但不能把首尾行的 SQL 摘要错配到新查询。
		base.SQLHash = ""
		base.SQLOperation = ""
		base.SQLSummary = ""
	}
	base.SampleTime = transition.SampleTime
	base.SessionStatus = transition.SessionStatus
	base.WaitEventType = transition.WaitEventType
	base.WaitEventName = transition.WaitEventName
	base.QueryID = transition.QueryID
	base.StateChangeTime = transition.StateChangeTime
	base.TransactionStartTime = transition.TransactionStartTime
	base.QueryStartTime = transition.QueryStartTime
	base.TransactionExecutionTime = transition.TransactionExecutionTime
	base.BlockedProcessID = transition.BlockedProcessID
	base.SessionID = lifecycle.SessionID
	return base
}

func postgresSessionPointerBaseV1(index int) string {
	return "/sessions/" + strconv.Itoa(index)
}

func postgresLifecyclePointerBase(index int) string {
	return "/session_lifecycles/" + strconv.Itoa(index)
}

func postgresLifecycleTransitionPointerBase(lifecycleIndex, transitionIndex int) string {
	return postgresLifecyclePointerBase(lifecycleIndex) + "/state_transitions/" + strconv.Itoa(transitionIndex)
}

// AnalysisSessions 返回诊断事实展示使用的“每 pid 最新代表行”视图。
// v1 payload 没有生命周期字段时回退原始 sessions，保持历史证据可回放。
func (r *PostgresEvidenceResult) AnalysisSessions() []PostgresSession {
	if r == nil {
		return nil
	}
	if len(r.SessionLifecycles) == 0 {
		return r.Sessions
	}
	out := make([]PostgresSession, 0, len(r.SessionLifecycles))
	for _, lifecycle := range r.SessionLifecycles {
		sample := lifecycle.LastSample
		if sample.SessionID == 0 && sample.SampleTime == "" {
			sample = lifecycle.FirstSample
		}
		out = append(out, sample)
	}
	return out
}

// SessionCount 返回当前证据视图下的会话/生命周期条数。
func (r *PostgresEvidenceResult) SessionCount() int {
	if r == nil {
		return 0
	}
	if len(r.SessionLifecycles) > 0 {
		return len(r.SessionLifecycles)
	}
	return len(r.Sessions)
}

// LockWaitSignalPresent 综合定稿标记、生命周期与 v1 原始行判断窗口内是否出现过锁信号。
func (r *PostgresEvidenceResult) LockWaitSignalPresent() bool {
	if r == nil {
		return false
	}
	if r.HasLockWaitSignal {
		return true
	}
	for _, lifecycle := range r.SessionLifecycles {
		if lifecycle.HasLockWaitSignal {
			return true
		}
	}
	for _, session := range r.Sessions {
		if PostgresSessionHasLockWait(session) {
			return true
		}
	}
	return false
}

// TopSQLEntries 返回独立快照优先的 Top SQL 视图；v1 回退嵌入数组。
func (r *PostgresEvidenceResult) TopSQLEntries() []PostgresTopSQL {
	if r == nil {
		return nil
	}
	if r.TopSQLEvidence != nil {
		return r.TopSQLEvidence.TopSQL
	}
	return r.TopSQL
}

// WaitEventEntries 返回独立快照优先的等待事件视图；v1 回退嵌入数组。
func (r *PostgresEvidenceResult) WaitEventEntries() []PostgresWaitEvent {
	if r == nil {
		return nil
	}
	if r.WaitEventEvidence != nil {
		return r.WaitEventEvidence.WaitEvents
	}
	return r.WaitEvents
}
