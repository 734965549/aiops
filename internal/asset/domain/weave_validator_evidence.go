package domain

// 会话/trace 证据验证器（adr-huawei-native-first-sync §3.3 第 2/3 项，W2）。
//
// 复用既有证据链：postgres 采集内存阶段 IP 精确匹配（adr-cmdb-trust-provenance
// 决策 4）与 SigNoz span 双端确定性解析（X5/P1-7）都把观测聚合为
// (source,target,depends_on) 候选并标注 source_types。验证器不重查证据原始数据，
// 只解释候选聚合结果——证据采集/归因/脱敏的全部复杂性留在既有管道。
//
// 两验证器相互独立注册：命中归因（审计"哪条证据链背书了这条边"）需要分开。

// weaveCandidateEvidenceHit 是候选证据解释的共享纯函数核心：
// 候选必须属于当前提议边、处于活体状态（proposed/confirmed），
// 且携带指定 T3 源类型。rejected/expired 候选不算数——rejected 是人工否证、
// expired 是长期未观测，背书时效由 decay 机制另行处理。
func weaveCandidateEvidenceHit(input WeaveValidationContext, sourceType string) (*DependencyCandidate, bool) {
	candidate := input.DependencyCandidate
	if candidate == nil || input.Proposal.RelationType != RelationDependsOn {
		return nil, false
	}
	// stale 端点不背书（与字段匹配验证器同口径）：会话/trace 证据是历史观测，
	// 不因其失效而篡改过去，但编织边代表现行拓扑——资源已删除时旧证据不能
	// 继续为"现在存在"背书。decay 链：资源删除→stale→不再命中→worker 降级；
	// 反向 stale 复活资源后守卫自动解除。
	if input.Source != nil && input.Source.SyncStatus == SyncStatusStale {
		return nil, false
	}
	if input.Target != nil && input.Target.SyncStatus == SyncStatusStale {
		return nil, false
	}
	if candidate.SourceResourceID != input.Proposal.SourceResourceID ||
		candidate.TargetResourceID != input.Proposal.TargetResourceID ||
		candidate.RelationType != input.Proposal.RelationType {
		return nil, false
	}
	if candidate.Status != DependencyCandidateStatusProposed && candidate.Status != DependencyCandidateStatusConfirmed {
		return nil, false
	}
	for _, st := range candidate.SourceTypes {
		if st == sourceType {
			return candidate, true
		}
	}
	return candidate, false
}

// weaveCandidateEvidenceIDs 取候选的可回放证据快照 ID（上限 10 条已由候选自身保证）。
func weaveCandidateEvidenceIDs(candidate *DependencyCandidate) []string {
	out := make([]string, 0, len(candidate.EvidenceRefs))
	for _, ref := range candidate.EvidenceRefs {
		if ref.EvidenceID != "" {
			out = append(out, ref.EvidenceID)
		}
	}
	return out
}

// weaveCandidateHasNameGradeEvidence 判定候选是否只有名称级会话证据。
// 名称级证据意味着"到目标库的会话真实存在、且自报应用名与源资源命名一致"——
// 会话是真实网络观测，但归属是名称推断，属间接证据而非确定性证明。
func weaveCandidateHasNameGradeEvidence(candidate *DependencyCandidate) bool {
	for _, st := range candidate.SourceTypes {
		switch st {
		case DependencySourcePostgresResourceName, DependencySourcePostgresServiceAlias, DependencySourcePostgresApplicationName:
			return true
		}
	}
	return false
}

// WeavePostgresSessionValidator 会话证据验证器（第 2 项）。
// verified：client_ip_exact_match（采集内存阶段完整客户端 IP 精确命中源资源私网 IP）；
// indirect：仅名称级会话证据（postgres_session_*，T1 语义——真实观测+名称归因）；
// none：无候选或候选不活体。
type WeavePostgresSessionValidator struct{}

func (WeavePostgresSessionValidator) Name() string { return "postgres_session" }

func (v WeavePostgresSessionValidator) Check(input WeaveValidationContext) WeaveVerdict {
	verdict := WeaveVerdict{Validator: v.Name(), Strength: WeaveVerdictNone}
	candidate, hit := weaveCandidateEvidenceHit(input, DependencySourceClientIPExactMatch)
	if candidate == nil {
		verdict.Reason = "no live candidate"
		return verdict
	}
	if hit {
		verdict.Strength = WeaveVerdictVerified
		verdict.EvidenceRefs = weaveCandidateEvidenceIDs(candidate)
		verdict.Reason = "client ip exact match sessions"
		return verdict
	}
	if weaveCandidateHasNameGradeEvidence(candidate) {
		verdict.Strength = WeaveVerdictIndirect
		verdict.EvidenceRefs = weaveCandidateEvidenceIDs(candidate)
		verdict.Reason = "name-grade session evidence only"
		return verdict
	}
	verdict.Reason = "no session evidence"
	return verdict
}

// WeaveTraceEvidenceValidator trace 证据验证器（第 3 项）。
// verified：trace_server_address（span 双端确定性解析命中）；none：否则。
// trace 证据是二值的——双端解析要么确定性命中要么不成立，无中间档；
// hostname 形式 server.address 不可解析是契约登记边界，不算间接证据。
type WeaveTraceEvidenceValidator struct{}

func (WeaveTraceEvidenceValidator) Name() string { return "trace_evidence" }

func (v WeaveTraceEvidenceValidator) Check(input WeaveValidationContext) WeaveVerdict {
	verdict := WeaveVerdict{Validator: v.Name(), Strength: WeaveVerdictNone}
	candidate, hit := weaveCandidateEvidenceHit(input, DependencySourceTraceServerAddress)
	if candidate == nil {
		verdict.Reason = "no live candidate"
		return verdict
	}
	if hit {
		verdict.Strength = WeaveVerdictVerified
		verdict.EvidenceRefs = weaveCandidateEvidenceIDs(candidate)
		verdict.Reason = "trace server address dual-end resolution"
		return verdict
	}
	verdict.Reason = "no trace evidence"
	return verdict
}
