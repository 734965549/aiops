package application

import (
	"context"
	"fmt"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// 编织边生命周期服务（adr-huawei-native-first-sync W5）——信任分层自治的纠偏闭环。
//
// 每轮对全部 ai_weave 边重验（与产出定级同一验证器管道、同一证据口径）：
//   - 证据增强 → 升档（hypothesis 获观测证据可升 verified，重验证正反馈）；
//   - 证据减弱 → 降档到证据当前支撑的档位（资源删除→stale→验证器不再命中→自然衰减，
//     stale 守卫在 W2 已就位，本服务无需特判）；
//   - 同对反向 ≥T3 权威边存在 → 冲突让步降 T0（manual/cloud_sync 权威更高，方向矛盾即证伪）；
//   - 降档/让步写聚合负样本（weave_edge kind）——编织幻觉率的反馈信号；
//   - 升级/不变不写负样本；稳态重复检测不重复计数（occurrence 保持"真实降档事件"语义）。
//
// 产出时事实（origin/confidence/reasoning_summary/ai_run_id）不可变——
// 重验只更新 trust_level/evidence_refs/verified_at 三个"当前真相"字段。

// weaveLifecycleScanLimit 单轮扫描上限。单批产出上限 50×20=1000 边/轮，
// 多轮累积受冲突/重复约束；2000 覆盖常规部署，超限截断如实记录
// （超出部分下轮仍按 id 升序扫到同一批前缀——v1 如实登记该限制，不做游标续传）。
const weaveLifecycleScanLimit = 2000

// AuditWeaveLifecycle 生命周期轮次汇总审计动作：有换档的轮次一条，不逐边写防洪泛（W3 先例）。
const AuditWeaveLifecycle AuditAction = "weave_lifecycle"

// WeaveLifecycleSummary 单轮执行统计（审计载荷与测试断言共用）。
type WeaveLifecycleSummary struct {
	Scanned         int  `json:"scanned"`
	Upgraded        int  `json:"upgraded"`
	Downgraded      int  `json:"downgraded"`
	ConflictYielded int  `json:"conflict_yielded"`
	Unchanged       int  `json:"unchanged"`
	Truncated       bool `json:"truncated"`
}

// TopologyWeaveLifecycleService 编织边生命周期服务。
type TopologyWeaveLifecycleService struct {
	resources  domain.ResourceRepository
	relations  domain.ResourceRelationRepository
	candidates domain.DependencyCandidateRepository
	negatives  domain.ResolutionNegativeSampleRepository
	audit      AuditRecorder
	now        func() time.Time
}

// NewTopologyWeaveLifecycleService 构造生命周期服务；negatives 可 nil（关闭统计旁路）。
func NewTopologyWeaveLifecycleService(
	resources domain.ResourceRepository,
	relations domain.ResourceRelationRepository,
	candidates domain.DependencyCandidateRepository,
	negatives domain.ResolutionNegativeSampleRepository,
	audit AuditRecorder,
) *TopologyWeaveLifecycleService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	return &TopologyWeaveLifecycleService{
		resources: resources, relations: relations, candidates: candidates,
		negatives: negatives, audit: audit, now: time.Now,
	}
}

// RunOnce 执行一轮重验；返回统计供 worker 日志/测试断言。装配失败返回错误（下轮重试）。
func (s *TopologyWeaveLifecycleService) RunOnce(ctx context.Context) (*WeaveLifecycleSummary, error) {
	if s == nil || s.resources == nil || s.relations == nil {
		return nil, fmt.Errorf("topology weave lifecycle service is not configured")
	}
	edges, err := s.relations.ListByOrigin(ctx, domain.RelationOriginAIWeave, weaveLifecycleScanLimit+1, 0)
	if err != nil {
		return nil, fmt.Errorf("scan weave edges: %w", err)
	}
	summary := &WeaveLifecycleSummary{}
	if len(edges) > weaveLifecycleScanLimit {
		summary.Truncated = true
		edges = edges[:weaveLifecycleScanLimit]
	}
	if len(edges) == 0 {
		return summary, nil
	}

	resources, err := s.resources.ListAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("load resources: %w", err)
	}
	resourceIndex := make(map[string]domain.Resource, len(resources))
	for _, res := range resources {
		resourceIndex[res.ID] = res
	}
	candidateIndex := loadWeaveCandidateIndex(ctx, s.candidates)
	reverseIndex := s.loadReverseAuthorityIndex(ctx, edges)

	now := s.now().UTC()
	for i := range edges {
		edge := &edges[i]
		validation := validateWeaveEdge(*edge, resourceIndex, resources, candidateIndex)
		conflicted := reverseIndex[weavePairKey(edge.TargetResourceID, edge.SourceResourceID, edge.RelationType)]
		decision := domain.DecideWeaveLifecycle(edge.TrustLevel, validation, conflicted)
		if decision.Transition == domain.WeaveLifecycleNone {
			summary.Unchanged++
			continue
		}
		if err := s.relations.UpdateTrustAndEvidence(ctx, edge.ID, decision.TargetTrust, validation.EvidenceRefs, &now); err != nil {
			// 更新失败的边不计入任何转换计数——审计计数只反映真实发生的换档。
			logger.From(ctx).Warn("weave lifecycle edge update failed",
				logger.Error(err), logger.String("relation_id", edge.ID))
			continue
		}
		applyWeaveTransitionCounters(summary, decision.Transition)
		s.recordWeaveNegative(ctx, *edge, decision, validation.Strength, resourceIndex, now)
	}
	summary.Scanned = len(edges)
	s.recordLifecycleAudit(ctx, summary)
	return summary, nil
}

func applyWeaveTransitionCounters(summary *WeaveLifecycleSummary, transition string) {
	switch transition {
	case domain.WeaveLifecycleUpgrade:
		summary.Upgraded++
	case domain.WeaveLifecycleDowngrade:
		summary.Downgraded++
	case domain.WeaveLifecycleConflictYield:
		summary.ConflictYielded++
	}
}

// loadReverseAuthorityIndex 装配反向权威边索引：键为边的正向 (source,target,type)，
// 查找方用反转后的键命中即证伪。编织边互不为权威（同为模型推断，互相证伪会双双湮灭）；
// T1/T2 低信任边不具裁决权（domain.IsReverseConflictAuthority）；装载失败降级为
// 空索引——本轮不做冲突判定（少判优于误判），下轮恢复。
func (s *TopologyWeaveLifecycleService) loadReverseAuthorityIndex(ctx context.Context, edges []domain.ResourceRelation) map[string]bool {
	endpointIDs := make(map[string]bool, len(edges)*2)
	for i := range edges {
		endpointIDs[edges[i].SourceResourceID] = true
		endpointIDs[edges[i].TargetResourceID] = true
	}
	ids := make([]string, 0, len(endpointIDs))
	for id := range endpointIDs {
		ids = append(ids, id)
	}
	relations, err := s.relations.ListByResourceIDs(ctx, ids)
	if err != nil {
		logger.From(ctx).Warn("weave lifecycle reverse index load failed, conflict detection degraded", logger.Error(err))
		return map[string]bool{}
	}
	out := make(map[string]bool, len(relations))
	for i := range relations {
		rel := &relations[i]
		if rel.Origin == domain.RelationOriginAIWeave {
			continue
		}
		if !domain.IsReverseConflictAuthority(rel.TrustLevel) {
			continue
		}
		out[weavePairKey(rel.SourceResourceID, rel.TargetResourceID, rel.RelationType)] = true
	}
	return out
}

// validateWeaveEdge 对持久化边重跑验证器管道——与产出定级同一输入装配口径。
func validateWeaveEdge(
	edge domain.ResourceRelation,
	resourceIndex map[string]domain.Resource,
	allResources []domain.Resource,
	candidateIndex map[string]*domain.DependencyCandidate,
) domain.WeavePipelineResult {
	input := domain.WeaveValidationContext{
		Proposal: domain.WeaveEdgeProposal{
			SourceResourceID: edge.SourceResourceID,
			TargetResourceID: edge.TargetResourceID,
			RelationType:     edge.RelationType,
		},
		RelatedResources: allResources,
	}
	if source, ok := resourceIndex[edge.SourceResourceID]; ok {
		res := source
		input.Source = &res
	}
	if target, ok := resourceIndex[edge.TargetResourceID]; ok {
		res := target
		input.Target = &res
	}
	if candidate, ok := candidateIndex[weavePairKey(edge.SourceResourceID, edge.TargetResourceID, edge.RelationType)]; ok {
		input.DependencyCandidate = candidate
	}
	return domain.RunWeaveValidators(input, domain.DefaultWeaveValidators())
}

// recordWeaveNegative 降档/让步写聚合负样本（best-effort 统计旁路，失败只记日志——
// 与解析负样本同一口径）。升级/不变不写；稳态不重复计数。
func (s *TopologyWeaveLifecycleService) recordWeaveNegative(
	ctx context.Context,
	edge domain.ResourceRelation,
	decision domain.WeaveLifecycleDecision,
	strength string,
	resourceIndex map[string]domain.Resource,
	now time.Time,
) {
	if s.negatives == nil || decision.NegativeReason == "" {
		return
	}
	sample := &domain.ResolutionNegativeSample{
		SampleID:    newWeaveRunID(),
		Kind:        domain.ResolutionNegativeKindWeaveEdge,
		ReasonCode:  decision.NegativeReason,
		ObservedKey: weaveNegativeObservedKey(edge),
		Detail:      edge.TrustLevel + "→" + decision.TargetTrust + " evidence=" + strength,
		FirstSeenAt: now,
		LastSeenAt:  now,
	}
	if source, ok := resourceIndex[edge.SourceResourceID]; ok {
		sample.IntegrationAccountID = source.IntegrationAccountID
		sample.Region = source.Region
		sample.CloudResourceID = source.CloudResourceID
	}
	if err := s.negatives.Upsert(ctx, sample); err != nil {
		logger.From(ctx).Warn("weave negative sample upsert failed",
			logger.String("reason_code", decision.NegativeReason), logger.Error(err))
	}
}

// weaveNegativeObservedKey 边对象键：内部业务 ID 非敏感（解析负样本同口径），255 截断对齐列宽。
func weaveNegativeObservedKey(edge domain.ResourceRelation) string {
	key := edge.SourceResourceID + "->" + edge.TargetResourceID + ":" + edge.RelationType
	if len(key) > 255 {
		return key[:255]
	}
	return key
}

// recordLifecycleAudit 有换档的轮次写一条汇总审计；全稳态轮次静默（防审计噪音淹没信号）。
func (s *TopologyWeaveLifecycleService) recordLifecycleAudit(ctx context.Context, summary *WeaveLifecycleSummary) {
	transitions := summary.Upgraded + summary.Downgraded + summary.ConflictYielded
	if transitions == 0 {
		return
	}
	if err := s.audit.Record(ctx, AuditRecord{
		ResourceType: "topology_weave_lifecycle",
		ResourceID:   "weave-lifecycle",
		Action:       AuditWeaveLifecycle,
		UserID:       "system",
		Payload: map[string]any{
			"scanned":          summary.Scanned,
			"upgraded":         summary.Upgraded,
			"downgraded":       summary.Downgraded,
			"conflict_yielded": summary.ConflictYielded,
			"unchanged":        summary.Unchanged,
			"truncated":        summary.Truncated,
		},
	}); err != nil {
		logger.From(ctx).Warn("weave lifecycle audit record failed", logger.Error(err))
	}
}
