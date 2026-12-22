package rdsconn

import (
	"fmt"
	"sort"
	"strings"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

// 连接使用率事实推导（adr 决策 4：事实由平台承担）。
// 指标事实只陈述测量值与阈值比较；会话事实只陈述保留样本中的状态分布，
// 不外推全实例并发分布，也不把 application_name 自报名当作身份结论。

type factDerivation struct {
	metricSeen     map[string]bool
	metricIndexes  map[string]int
	activitySeen   map[string]bool
	lockSeen       map[string]bool
	workloadSeen   map[string]bool
	parametersSeen map[string]bool
}

func newFactDerivation() *factDerivation {
	return &factDerivation{
		metricSeen: map[string]bool{}, metricIndexes: map[string]int{},
		activitySeen: map[string]bool{}, lockSeen: map[string]bool{},
		workloadSeen: map[string]bool{}, parametersSeen: map[string]bool{},
	}
}

// DeriveFacts 从证据集合推导连接使用率事实。指标信封按序列 evidence_id 去重：
// 伴随资源聚合视图会被多个独立快照信封共享，不能重复生成同一序列事实。
func (s *Scenario) DeriveFacts(items []engine.Evidence) []engine.Fact {
	deriver := newFactDerivation()
	facts := make([]engine.Fact, 0, 10)
	for _, item := range items {
		if item.Status != "ok" {
			continue
		}
		if result := metricPayload(item.Payload); result != nil {
			facts = append(facts, deriver.metricFacts(result, item.EvidenceID, item.Purpose)...)
		}
		if activity := postgresPayload(item.Payload); activity != nil {
			facts = append(facts, deriver.activityFacts(activity)...)
		}
		if lock := lockPayload(item.Payload); lock != nil {
			facts = append(facts, deriver.lockFacts(lock)...)
		}
		if workload := workloadPayload(item.Payload); workload != nil {
			facts = append(facts, deriver.workloadFacts(workload)...)
		}
		if parameters := rdsParametersPayload(item.Payload); parameters != nil {
			facts = append(facts, deriver.rdsParameterFacts(parameters)...)
		}
	}
	return facts
}

func metricPayload(payload any) *evidence.MetricEvidenceResult {
	switch typed := payload.(type) {
	case *evidence.MetricEvidenceResult:
		if typed != nil && typed.Status == evidence.EvidenceStatusOK {
			return typed
		}
	case evidence.MetricEvidenceResult:
		if typed.Status == evidence.EvidenceStatusOK {
			return &typed
		}
	}
	return nil
}

func postgresPayload(payload any) *evidence.PostgresEvidenceResult {
	switch typed := payload.(type) {
	case *evidence.PostgresEvidenceResult:
		if typed != nil && typed.Status == evidence.EvidenceStatusOK {
			return typed
		}
	case evidence.PostgresEvidenceResult:
		if typed.Status == evidence.EvidenceStatusOK {
			return &typed
		}
	}
	return nil
}

func lockPayload(payload any) *evidence.PostgresLockEvidenceResult {
	switch typed := payload.(type) {
	case *evidence.PostgresLockEvidenceResult:
		return typed
	case evidence.PostgresLockEvidenceResult:
		return &typed
	}
	return nil
}

func workloadPayload(payload any) *evidence.WorkloadResolutionEvidenceResult {
	switch typed := payload.(type) {
	case *evidence.WorkloadResolutionEvidenceResult:
		return typed
	case evidence.WorkloadResolutionEvidenceResult:
		return &typed
	}
	return nil
}

func rdsParametersPayload(payload any) *evidence.RDSParametersEvidenceResult {
	switch typed := payload.(type) {
	case *evidence.RDSParametersEvidenceResult:
		return typed
	case evidence.RDSParametersEvidenceResult:
		return &typed
	}
	return nil
}

func (d *factDerivation) activityFacts(activity *evidence.PostgresEvidenceResult) []engine.Fact {
	if activity == nil || activity.EvidenceID == "" || d.activitySeen[activity.EvidenceID] {
		return nil
	}
	d.activitySeen[activity.EvidenceID] = true
	facts := []engine.Fact{}
	if fact, ok := sessionDistributionFact(activity); ok {
		facts = append(facts, fact)
	}
	if fact, ok := idleInTransactionConnectionFact(activity); ok {
		facts = append(facts, fact)
	}
	facts = append(facts, d.lockFacts(activity.LockEvidence)...)
	facts = append(facts, d.workloadFacts(activity.WorkloadResolutionEvidence)...)
	return facts
}

func sessionDistributionFact(activity *evidence.PostgresEvidenceResult) (engine.Fact, bool) {
	sessions := latestSessionStates(activity)
	if len(sessions) == 0 {
		return engine.Fact{}, false
	}
	active, idle, idleInTransaction, other := 0, 0, 0, 0
	for _, session := range sessions {
		switch strings.ToLower(strings.TrimSpace(session.SessionStatus)) {
		case "active":
			active++
		case "idle":
			idle++
		case "idle in transaction":
			idleInTransaction++
		default:
			other++
		}
	}
	parts := []string{fmt.Sprintf("历史会话证据保留 %d 个连接会话：最新状态 active=%d、idle=%d、idle in transaction=%d、其他=%d",
		len(sessions), active, idle, idleInTransaction, other)}
	if activity.Truncated {
		parts = append(parts, "会话证据已截断")
	}
	parts = append(parts, "样本只代表已保留会话，不能外推全实例并发分布")
	return engine.Fact{Kind: "session_status_distribution", Statement: strings.Join(parts, "；"), EvidenceIDs: []string{activity.EvidenceID}}, true
}

func idleInTransactionConnectionFact(activity *evidence.PostgresEvidenceResult) (engine.Fact, bool) {
	count := 0
	maxSeconds := int32(0)
	for _, session := range latestSessionStates(activity) {
		if !strings.EqualFold(strings.TrimSpace(session.SessionStatus), "idle in transaction") {
			continue
		}
		count++
		if session.TransactionExecutionTime > maxSeconds {
			maxSeconds = session.TransactionExecutionTime
		}
	}
	if count == 0 {
		return engine.Fact{}, false
	}
	statement := fmt.Sprintf("其中 %d 个会话最新状态为 idle in transaction，最大已观测事务时长 %d 秒；该状态会持有连接，但是否足以解释连接使用率仍需结合连接池配置、并发规模与 max_connections", count, maxSeconds)
	return engine.Fact{Kind: "idle_in_transaction_connection", Statement: statement, EvidenceIDs: []string{activity.EvidenceID}}, true
}

func latestSessionStates(activity *evidence.PostgresEvidenceResult) []evidence.PostgresSession {
	if activity == nil {
		return nil
	}
	if len(activity.SessionLifecycles) > 0 {
		out := make([]evidence.PostgresSession, 0, len(activity.SessionLifecycles))
		for _, lifecycle := range activity.SessionLifecycles {
			sample := lifecycle.LastSample
			if sample.SessionID == 0 && sample.SampleTime == "" {
				sample = lifecycle.FirstSample
			}
			if sample.SessionID != 0 {
				out = append(out, sample)
			}
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].SessionID < out[j].SessionID })
		return out
	}
	type candidate struct {
		session evidence.PostgresSession
		index   int
	}
	latest := map[int32]candidate{}
	for i, session := range activity.Sessions {
		current, exists := latest[session.SessionID]
		if !exists {
			latest[session.SessionID] = candidate{session: session, index: i}
			continue
		}
		currentTS, currentOK := evidence.ParsePostgresSampleTimeUnix(current.session.SampleTime)
		candidateTS, candidateOK := evidence.ParsePostgresSampleTimeUnix(session.SampleTime)
		if candidateOK && (!currentOK || candidateTS >= currentTS) || (!currentOK && !candidateOK && i > current.index) {
			latest[session.SessionID] = candidate{session: session, index: i}
		}
	}
	out := make([]evidence.PostgresSession, 0, len(latest))
	for _, item := range latest {
		out = append(out, item.session)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SessionID < out[j].SessionID })
	return out
}

func (d *factDerivation) lockFacts(lock *evidence.PostgresLockEvidenceResult) []engine.Fact {
	if lock == nil || lock.Status != evidence.EvidenceStatusOK || lock.EvidenceID == "" || d.lockSeen[lock.EvidenceID] {
		return nil
	}
	d.lockSeen[lock.EvidenceID] = true
	facts := make([]engine.Fact, 0, 3)
	for i, edge := range lock.Edges {
		if i >= 3 {
			break
		}
		statement := fmt.Sprintf("锁阻塞关系：会话 %d 被会话 %d 阻塞；该关系只证明直接阻塞，不证明阻塞者就是连接增长根因", edge.Blocked.PID, edge.Blocking.PID)
		facts = append(facts, engine.Fact{Kind: "postgres_lock", Statement: statement, EvidenceIDs: []string{lock.EvidenceID}, Pointer: fmt.Sprintf("/edges/%d", i)})
	}
	return facts
}

func (d *factDerivation) workloadFacts(workload *evidence.WorkloadResolutionEvidenceResult) []engine.Fact {
	if workload == nil || workload.Status != evidence.EvidenceStatusOK || workload.EvidenceID == "" || d.workloadSeen[workload.EvidenceID] {
		return nil
	}
	d.workloadSeen[workload.EvidenceID] = true
	best, ok := workload.BestResolution()
	if !ok {
		return nil
	}
	pointer := ""
	for i, item := range workload.Resolutions {
		if item.PID == best.PID {
			pointer = fmt.Sprintf("/resolutions/%d", i)
			break
		}
	}
	var subject string
	switch best.Granularity {
	case evidence.WorkloadGranularityWorkload:
		subject = fmt.Sprintf("工作负载 %s/%s/%s", best.Namespace, best.WorkloadKind, best.WorkloadName)
	case evidence.WorkloadGranularityNode:
		subject = "节点 " + best.NodeName + "（只能证明来源主机，不能证明具体工作负载）"
	case evidence.WorkloadGranularityResource:
		subject = "非容器资源 " + firstNonEmpty(best.OwnerResourceID, best.NodeName)
	default:
		return nil
	}
	statement := fmt.Sprintf("连接来源经网络与编排层事实解析到%s（pid %d）；该结论不依赖 application_name 自报名", subject, best.PID)
	return []engine.Fact{{Kind: "workload_resolution", Statement: statement, EvidenceIDs: []string{workload.EvidenceID}, Pointer: pointer}}
}

func (d *factDerivation) rdsParameterFacts(parameters *evidence.RDSParametersEvidenceResult) []engine.Fact {
	if parameters == nil || parameters.Status != evidence.EvidenceStatusOK || parameters.EvidenceID == "" || d.parametersSeen[parameters.EvidenceID] {
		return nil
	}
	d.parametersSeen[parameters.EvidenceID] = true
	for i, parameter := range parameters.Parameters {
		if !strings.EqualFold(strings.TrimSpace(parameter.Name), "max_connections") {
			continue
		}
		statement := fmt.Sprintf("实例参数 max_connections 当前生效值为 %s；该值是解释连接使用百分比的基数", parameter.Value)
		return []engine.Fact{{Kind: "rds_connection_capacity", Statement: statement, EvidenceIDs: []string{parameters.EvidenceID}, Pointer: fmt.Sprintf("/parameters/%d", i)}}
	}
	return nil
}
