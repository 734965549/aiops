package engine

import "time"

// 证据新鲜度分级（adr 决策 5）：历史类证据会话内长期复用；
// "当前状态"类采集设 TTL，过期后须由模型显式申请刷新。
const defaultCurrentStateTTL = 5 * time.Minute

// evidenceFreshnessClass 把证据类型分为历史类与当前状态类。
// 历史类：指标曲线、历史会话快照——内容不随当前时间变化。
// 当前状态类：会话活动、锁等待、连接数等即时采集。
var currentStateTypes = map[string]bool{
	"postgres_activity":    true,
	"postgres_lock":        true,
	"postgres_top_sql":     true,
	"postgres_wait_events": true,
	"postgres_db_log":      true,
	"workload_resolution":  true,
	"application_log":      true,
	"trace":                true,
	"process_list":         true,
	"connection_count":     true,
	"cmdb_topology":        true,
}

// ReusableEvidence 是会话内可复用证据的判定视图。
type ReusableEvidence struct {
	EvidenceID  string
	Type        string
	Status      string
	CollectedAt time.Time
}

// EvidenceReuseDecision 是单条证据的复用判定结果。
type EvidenceReuseDecision struct {
	EvidenceID string
	Reusable   bool
	Reason     string // fresh/historical/expired/non_ok
}

// EvaluateEvidenceReuse 判定证据在当前时刻可否复用：
// status 非 ok 的证据不可复用（失败证据不代表事实）；
// 历史类证据会话内长期复用；当前状态类超过 TTL 判定过期。
func EvaluateEvidenceReuse(ev ReusableEvidence, now time.Time) EvidenceReuseDecision {
	decision := EvidenceReuseDecision{EvidenceID: ev.EvidenceID}
	if ev.Status != "ok" {
		decision.Reason = "non_ok"
		return decision
	}
	if !currentStateTypes[ev.Type] {
		decision.Reusable = true
		decision.Reason = "historical"
		return decision
	}
	if now.Sub(ev.CollectedAt) <= defaultCurrentStateTTL {
		decision.Reusable = true
		decision.Reason = "fresh"
		return decision
	}
	decision.Reason = "expired"
	return decision
}

// FilterReusableEvidence 返回可复用证据 ID 集合与逐条判定（审计 evidence_reused 计数用）。
func FilterReusableEvidence(items []ReusableEvidence, now time.Time) (reusable map[string]bool, decisions []EvidenceReuseDecision) {
	reusable = make(map[string]bool, len(items))
	decisions = make([]EvidenceReuseDecision, 0, len(items))
	for _, ev := range items {
		d := EvaluateEvidenceReuse(ev, now)
		decisions = append(decisions, d)
		if d.Reusable {
			reusable[ev.EvidenceID] = true
		}
	}
	return reusable, decisions
}
