package application

import (
	"context"
	"testing"

	"github.com/734965549/aiops/internal/asset/domain"
)

// 编织边生命周期服务测试（W5 ADR 指定验证：decay/冲突单测）。
// 全链路：扫描 → 装配 → 重验 → 决策 → 持久化 + 负样本 + 审计。

type weaveLifecycleFixture struct {
	service    *TopologyWeaveLifecycleService
	resources  *fakeResRepo
	relations  *fakeRelationRepo
	candidates *fakeDependencyCandidateRepo
	negatives  *fakeNegativeRepo
	audit      *captureAuditRecorder
}

func newWeaveLifecycleFixture() *weaveLifecycleFixture {
	resources := &fakeResRepo{}
	relations := &fakeRelationRepo{}
	candidates := &fakeDependencyCandidateRepo{}
	negatives := &fakeNegativeRepo{}
	audit := &captureAuditRecorder{}
	service := NewTopologyWeaveLifecycleService(resources, relations, candidates, negatives, audit)
	return &weaveLifecycleFixture{
		service: service, resources: resources, relations: relations,
		candidates: candidates, negatives: negatives, audit: audit,
	}
}

func weaveEdgeRow(id, source, target, relType, trust string) domain.ResourceRelation {
	return domain.ResourceRelation{
		ID: id, SourceResourceID: source, TargetResourceID: target,
		RelationType: relType, Origin: domain.RelationOriginAIWeave,
		TrustLevel: trust, AIRunID: "run-1",
	}
}

func liveCandidateRow(source, target string, sourceTypes []string) domain.DependencyCandidate {
	return domain.DependencyCandidate{
		ID: "cand-1", SourceResourceID: source, TargetResourceID: target,
		RelationType: domain.RelationDependsOn, Status: domain.DependencyCandidateStatusConfirmed,
		SourceTypes:  sourceTypes,
		EvidenceRefs: []domain.DependencyEvidenceRef{{EvidenceID: "ev-1"}},
	}
}

func findRelation(rows []domain.ResourceRelation, id string) *domain.ResourceRelation {
	for i := range rows {
		if rows[i].ID == id {
			return &rows[i]
		}
	}
	return nil
}

func TestWeaveLifecycleStableVerifiedEdgeUnchanged(t *testing.T) {
	f := newWeaveLifecycleFixture()
	// ecs-1 labels 引用 vpc-1——字段匹配仍命中，verified 边稳态不变。
	f.resources.rows = append(f.resources.rows,
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "ecs-cloud-1", map[string]string{"vpc_id": "vpc-cloud-1"}),
		weaveTestCloudResource("vpc-1", "acc-1", "cn-north-4", "vpc", "vpc-cloud-1", nil),
	)
	f.relations.rows = append(f.relations.rows, weaveEdgeRow("rel-1", "ecs-1", "vpc-1", domain.RelationLocatedIn, domain.TrustT3))

	summary, err := f.service.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if summary.Scanned != 1 || summary.Unchanged != 1 || summary.Downgraded != 0 || summary.Upgraded != 0 {
		t.Fatalf("summary = %+v want scanned=1 unchanged=1", summary)
	}
	if findRelation(f.relations.rows, "rel-1").TrustLevel != domain.TrustT3 {
		t.Fatalf("stable edge should keep T3")
	}
	// 全稳态轮次不写审计（防噪音淹没信号）。
	if len(f.audit.records) != 0 {
		t.Fatalf("stable round should be audit-silent, got %d records", len(f.audit.records))
	}
	if len(f.negatives.rows) != 0 {
		t.Fatalf("stable round should not write negative samples")
	}
}

func TestWeaveLifecycleStaleEndpointDecays(t *testing.T) {
	f := newWeaveLifecycleFixture()
	// 目标资源转 stale（云端删除）——W2 stale 守卫使字段匹配不再命中，
	// verified 边沿证据映射直降 T0。这是 decay 链的核心场景：
	// 资源删除→stale→验证器不再背书→降档，消费门禁自动失效。
	vpc := weaveTestCloudResource("vpc-1", "acc-1", "cn-north-4", "vpc", "vpc-cloud-1", nil)
	vpc.SyncStatus = domain.SyncStatusStale
	f.resources.rows = append(f.resources.rows,
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "ecs-cloud-1", map[string]string{"vpc_id": "vpc-cloud-1"}),
		vpc,
	)
	f.relations.rows = append(f.relations.rows, weaveEdgeRow("rel-1", "ecs-1", "vpc-1", domain.RelationLocatedIn, domain.TrustT3))

	summary, err := f.service.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if summary.Downgraded != 1 {
		t.Fatalf("summary = %+v want downgraded=1", summary)
	}
	edge := findRelation(f.relations.rows, "rel-1")
	if edge.TrustLevel != domain.TrustT0 {
		t.Fatalf("decayed edge trust = %s want T0", edge.TrustLevel)
	}
	if edge.VerifiedAt == nil {
		t.Fatalf("transition should refresh verified_at")
	}
	// 负样本：evidence_lost，detail 记录 T3→T0 转换。
	if len(f.negatives.rows) != 1 {
		t.Fatalf("want 1 negative sample, got %d", len(f.negatives.rows))
	}
	sample := f.negatives.rows[0]
	if sample.Kind != domain.ResolutionNegativeKindWeaveEdge || sample.ReasonCode != domain.ResolutionReasonWeaveEvidenceLost {
		t.Fatalf("sample kind/reason = %s/%s", sample.Kind, sample.ReasonCode)
	}
	if sample.IntegrationAccountID != "acc-1" || sample.Region != "cn-north-4" {
		t.Fatalf("sample should carry source resource account/region, got %s/%s", sample.IntegrationAccountID, sample.Region)
	}
	// 有换档轮次写一条汇总审计。
	if len(f.audit.records) != 1 || f.audit.records[0].Action != AuditWeaveLifecycle {
		t.Fatalf("want 1 lifecycle audit, got %+v", f.audit.records)
	}
}

func TestWeaveLifecycleHypothesisUpgradesOnEvidence(t *testing.T) {
	f := newWeaveLifecycleFixture()
	// hypothesis 边获得 trace 双端证据——重验证正反馈：正确推断被观测擢升。
	f.resources.rows = append(f.resources.rows,
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "ecs-cloud-1", nil),
		weaveTestCloudResource("rds-1", "acc-1", "cn-north-4", "rds", "rds-cloud-1", nil),
	)
	f.relations.rows = append(f.relations.rows, weaveEdgeRow("rel-1", "ecs-1", "rds-1", domain.RelationDependsOn, domain.TrustT0))
	f.candidates.rows = append(f.candidates.rows, liveCandidateRow("ecs-1", "rds-1", []string{domain.DependencySourceTraceServerAddress}))

	summary, err := f.service.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if summary.Upgraded != 1 {
		t.Fatalf("summary = %+v want upgraded=1", summary)
	}
	edge := findRelation(f.relations.rows, "rel-1")
	if edge.TrustLevel != domain.TrustT3 {
		t.Fatalf("upgraded edge trust = %s want T3", edge.TrustLevel)
	}
	// 升级不写负样本（正反馈不是质量问题信号）。
	if len(f.negatives.rows) != 0 {
		t.Fatalf("upgrade should not write negative samples")
	}
	// 证据引用随升级刷新。
	if len(edge.EvidenceRefs) == 0 {
		t.Fatalf("upgrade should refresh evidence refs")
	}
}

func TestWeaveLifecycleNameGradeEvidenceUpgradesToInferred(t *testing.T) {
	f := newWeaveLifecycleFixture()
	// 名称级会话证据（真实观测+名称归因）支撑 inferred/T1 而非 verified——
	// 间接证据的定级语义钉扎。
	f.resources.rows = append(f.resources.rows,
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "ecs-cloud-1", nil),
		weaveTestCloudResource("rds-1", "acc-1", "cn-north-4", "rds", "rds-cloud-1", nil),
	)
	f.relations.rows = append(f.relations.rows, weaveEdgeRow("rel-1", "ecs-1", "rds-1", domain.RelationDependsOn, domain.TrustT0))
	f.candidates.rows = append(f.candidates.rows, liveCandidateRow("ecs-1", "rds-1", []string{domain.DependencySourcePostgresResourceName}))

	summary, err := f.service.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if summary.Upgraded != 1 {
		t.Fatalf("summary = %+v want upgraded=1", summary)
	}
	if edge := findRelation(f.relations.rows, "rel-1"); edge.TrustLevel != domain.TrustT1 {
		t.Fatalf("name-grade evidence should upgrade to T1, got %s", edge.TrustLevel)
	}
}

func TestWeaveLifecycleExpiredCandidateEvidenceDecay(t *testing.T) {
	f := newWeaveLifecycleFixture()
	// inferred 边的支撑候选被 decay worker 转 expired——证据链断裂传导：
	// 候选过期 → 不再计入活体证据 → 验证器不再背书 → 边降 T0。
	f.resources.rows = append(f.resources.rows,
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "ecs-cloud-1", nil),
		weaveTestCloudResource("rds-1", "acc-1", "cn-north-4", "rds", "rds-cloud-1", nil),
	)
	f.relations.rows = append(f.relations.rows, weaveEdgeRow("rel-1", "ecs-1", "rds-1", domain.RelationDependsOn, domain.TrustT1))
	expired := liveCandidateRow("ecs-1", "rds-1", []string{domain.DependencySourcePostgresResourceName})
	expired.Status = domain.DependencyCandidateStatusExpired
	f.candidates.rows = append(f.candidates.rows, expired)

	summary, err := f.service.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if summary.Downgraded != 1 {
		t.Fatalf("summary = %+v want downgraded=1", summary)
	}
	if edge := findRelation(f.relations.rows, "rel-1"); edge.TrustLevel != domain.TrustT0 {
		t.Fatalf("evidence-expired edge should decay to T0, got %s", edge.TrustLevel)
	}
}

func TestWeaveLifecycleConflictYieldByReverseManualEdge(t *testing.T) {
	f := newWeaveLifecycleFixture()
	// ADR §3.2 语义矛盾场景：AI 说 ecs-1→rds-1，人工登记 rds-1→ecs-1（T4）。
	// manual 权威更高——编织边让步降 T0 + 冲突负样本。
	f.resources.rows = append(f.resources.rows,
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "ecs-cloud-1", nil),
		weaveTestCloudResource("rds-1", "acc-1", "cn-north-4", "rds", "rds-cloud-1", nil),
	)
	f.relations.rows = append(f.relations.rows,
		weaveEdgeRow("rel-weave", "ecs-1", "rds-1", domain.RelationDependsOn, domain.TrustT1),
		domain.ResourceRelation{
			ID: "rel-manual", SourceResourceID: "rds-1", TargetResourceID: "ecs-1",
			RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual, TrustLevel: domain.TrustT4,
		},
	)

	summary, err := f.service.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if summary.ConflictYielded != 1 {
		t.Fatalf("summary = %+v want conflict_yielded=1", summary)
	}
	if edge := findRelation(f.relations.rows, "rel-weave"); edge.TrustLevel != domain.TrustT0 {
		t.Fatalf("conflicted edge should yield to T0, got %s", edge.TrustLevel)
	}
	if len(f.negatives.rows) != 1 || f.negatives.rows[0].ReasonCode != domain.ResolutionReasonWeaveConflictYield {
		t.Fatalf("want conflict_yield negative sample, got %+v", f.negatives.rows)
	}
	// 人工边自身不受影响（非编织边不在扫描面）。
	if edge := findRelation(f.relations.rows, "rel-manual"); edge.TrustLevel != domain.TrustT4 {
		t.Fatalf("manual edge must not be touched, got %s", edge.TrustLevel)
	}
}

func TestWeaveLifecycleLowTrustReverseDoesNotYield(t *testing.T) {
	f := newWeaveLifecycleFixture()
	// T1 反向边不具裁决权——低信任对低信任不产生证伪（防互相噪音湮灭）。
	f.resources.rows = append(f.resources.rows,
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "ecs-cloud-1", nil),
		weaveTestCloudResource("rds-1", "acc-1", "cn-north-4", "rds", "rds-cloud-1", nil),
	)
	f.relations.rows = append(f.relations.rows,
		weaveEdgeRow("rel-weave", "ecs-1", "rds-1", domain.RelationDependsOn, domain.TrustT1),
		domain.ResourceRelation{
			ID: "rel-reverse-t1", SourceResourceID: "rds-1", TargetResourceID: "ecs-1",
			RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIAuto, TrustLevel: domain.TrustT1,
		},
	)
	// 正向边带名称级证据支撑 T1 稳态——隔离变量：若反向 T1 有误判裁决权，
	// 边会被压到 T0（yield 覆盖证据）；无裁决权则证据维持 T1。
	f.candidates.rows = append(f.candidates.rows, liveCandidateRow("ecs-1", "rds-1", []string{domain.DependencySourcePostgresResourceName}))

	summary, err := f.service.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if summary.ConflictYielded != 0 {
		t.Fatalf("T1 reverse should not trigger yield, summary = %+v", summary)
	}
	if edge := findRelation(f.relations.rows, "rel-weave"); edge.TrustLevel != domain.TrustT1 {
		t.Fatalf("evidence-backed edge should keep T1 against non-authoritative reverse, got %s", edge.TrustLevel)
	}
}

func TestWeaveLifecycleWeaveReverseMutualAnnihilationPrevented(t *testing.T) {
	f := newWeaveLifecycleFixture()
	// 两条方向相反的编织边互不为权威——同为模型推断，互相证伪会双双湮灭。
	// 设计钉扎：它们各自按证据评估，不因对方存在而让步。
	f.resources.rows = append(f.resources.rows,
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "ecs-cloud-1", nil),
		weaveTestCloudResource("rds-1", "acc-1", "cn-north-4", "rds", "rds-cloud-1", nil),
	)
	f.relations.rows = append(f.relations.rows,
		weaveEdgeRow("rel-a-b", "ecs-1", "rds-1", domain.RelationDependsOn, domain.TrustT1),
		weaveEdgeRow("rel-b-a", "rds-1", "ecs-1", domain.RelationDependsOn, domain.TrustT1),
	)

	summary, err := f.service.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if summary.ConflictYielded != 0 {
		t.Fatalf("weave-on-weave reverse must not yield, summary = %+v", summary)
	}
	// 两条边均无证据 → 都按证据评估降 T0（证据语义而非冲突语义）。
	if summary.Downgraded != 2 {
		t.Fatalf("both edges should decay by evidence, summary = %+v", summary)
	}
}

func TestWeaveLifecycleSteadyStateConflictNoRepeatSample(t *testing.T) {
	f := newWeaveLifecycleFixture()
	// 已 T0 的边仍被冲突：稳态不重复计数——occurrence 保持真实降档事件语义。
	f.resources.rows = append(f.resources.rows,
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "ecs-cloud-1", nil),
		weaveTestCloudResource("rds-1", "acc-1", "cn-north-4", "rds", "rds-cloud-1", nil),
	)
	f.relations.rows = append(f.relations.rows,
		weaveEdgeRow("rel-weave", "ecs-1", "rds-1", domain.RelationDependsOn, domain.TrustT0),
		domain.ResourceRelation{
			ID: "rel-manual", SourceResourceID: "rds-1", TargetResourceID: "ecs-1",
			RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginManual, TrustLevel: domain.TrustT4,
		},
	)

	summary, err := f.service.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if summary.ConflictYielded != 0 || len(f.negatives.rows) != 0 {
		t.Fatalf("steady-state conflict should not re-count, summary=%+v samples=%d", summary, len(f.negatives.rows))
	}
}

func TestWeaveLifecycleEmptyScanNoop(t *testing.T) {
	f := newWeaveLifecycleFixture()
	summary, err := f.service.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if summary.Scanned != 0 || len(f.audit.records) != 0 {
		t.Fatalf("empty scan should be silent noop, got %+v", summary)
	}
}

func TestWeaveLifecycleNonWeaveEdgesUntouched(t *testing.T) {
	f := newWeaveLifecycleFixture()
	// 扫描面只覆盖 ai_weave——manual/ai_auto/cloud_sync 边不被生命周期触碰
	//（它们是权威而非被纠偏对象）。
	f.resources.rows = append(f.resources.rows,
		weaveTestCloudResource("ecs-1", "acc-1", "cn-north-4", "ecs", "ecs-cloud-1", nil),
		weaveTestCloudResource("rds-1", "acc-1", "cn-north-4", "rds", "rds-cloud-1", nil),
	)
	f.relations.rows = append(f.relations.rows,
		domain.ResourceRelation{
			ID: "rel-ai-auto", SourceResourceID: "ecs-1", TargetResourceID: "rds-1",
			RelationType: domain.RelationDependsOn, Origin: domain.RelationOriginAIAuto, TrustLevel: domain.TrustT1,
		},
	)

	summary, err := f.service.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if summary.Scanned != 0 {
		t.Fatalf("non-weave edges must not be scanned, got %d", summary.Scanned)
	}
	if edge := findRelation(f.relations.rows, "rel-ai-auto"); edge.TrustLevel != domain.TrustT1 {
		t.Fatalf("ai_auto edge must not be touched")
	}
}
