package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/logger"
	"github.com/google/uuid"
)

// 编织执行管道（adr-huawei-native-first-sync §3.1，W3）。
//
// 单轮执行流程：装配活跃云资源 → 按（账号,Region）分区切块 → 成本上限裁剪 →
// 逐批推理/解析/验证/分级持久化 → 批次 finalize + 汇总审计。
// 批次级原子性：单批解析失败只影响该批（计 batches_failed，其余批次照常）；
// 运行级失败（装配 DB 故障）整批记 failed。计数器逐批增量落库——
// 进程崩溃时批次记录保留已完成部分的真实进展，不夸大不抹零。

// weaveCandidateScanLimit 单轮装载的活体证据候选上限（proposed/confirmed 各计）。
// 候选表由 decay worker 控制生命周期，量级在数百到数千；超限截断宁可少带证据
// 提示也不让装配内存失控（验证器上下文与 prompt 提示共用同一索引）。
const weaveCandidateScanLimit = 2000

func newWeaveRunID() string { return uuid.NewString() }

// weaveBatch 一个推理批次：同账号同 Region 的一组资源。
type weaveBatch struct {
	accountID string
	region    string
	resources []domain.Resource
}

// executeRun 执行一轮编织；所有失败路径都 finalize 批次，不留 running 孤儿。
func (s *TopologyWeaveService) executeRun(ctx context.Context, run *domain.TopologyWeaveRun) {
	log := logger.From(ctx)
	resources, err := s.resources.ListAll(ctx)
	if err != nil {
		s.finalizeRun(ctx, run, domain.WeaveRunStatusFailed, "assembly failed: load resources")
		log.Warn("topology weave assembly failed", logger.Error(err), logger.String("run_id", run.RunID))
		return
	}
	// 证据候选装载前置（W-fix-2）：亲和切批需要候选对作为亲和信号——
	// 证据对切散后会从两批 prompt 同时消失，与相关资源切散属同一缺陷类。
	candidateIndex := loadWeaveCandidateIndex(ctx, s.candidates)
	batches := partitionWeaveBatches(resources, candidateIndex, s.batchSize)
	// 同名歧义统计必须在裁剪前对全量批次进行（W-fix-3）——歧义是世界事实：
	// 被裁剪批次中的同名资源同样构成歧义，漏计会让模型误以为名称唯一。
	partitionNameCounts := weavePartitionNameCounts(batches)
	run.ResourceCount = countWeaveBatchResources(batches)
	// batch_count 是成本上限裁剪前的计划批次数——审计不变式：
	// batches_completed + batches_failed + batches_capped == batch_count。
	plannedBatches := len(batches)
	run.BatchCount = plannedBatches
	run.BatchOffset = 0
	// 成本上限：超出 max_batches 的批次不执行，计 capped——成本纪律的可审计证据。
	if plannedBatches > s.maxBatches {
		run.BatchesCapped = plannedBatches - s.maxBatches
		if run.TriggerType == domain.WeaveRunTriggerPeriodic {
			// 周期触发按上一已结束周期批次推进窗口偏移，轮转覆盖全部计划批次；
			// 上轮状态加载失败时保守从 offset 0 重跑，不跳过未覆盖批次。
			previous, err := s.runs.LatestFinishedByTrigger(ctx, domain.WeaveRunTriggerPeriodic, run.RunID)
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				log.Warn("topology weave periodic batch cursor load failed, start from offset 0",
					logger.Error(err), logger.String("run_id", run.RunID))
			}
			if previous != nil {
				run.BatchOffset = resolvePeriodicBatchOffset(previous, plannedBatches)
			}
			batches = selectWeaveBatchWindow(batches, run.BatchOffset, s.maxBatches)
		} else {
			batches = batches[:s.maxBatches]
		}
	}

	// 既有边全量装载一次，内存索引供 prompt 投影与验证器上下文共用。
	resourceIndex := indexWeaveResources(batches)
	edgeIndex := s.loadRelationIndex(ctx, resourceIndex)

	// W-fix-4b：查询期派生覆盖一次性计算（纯函数，与拓扑服务同源 deriveCloudRelations）。
	// 双消费：①注入 existing_edges 投影——模型看见确定性覆盖后停止复述（复验 813/813
	// verified 全部与派生同 triple 的浪费通道）；②pair 级权威覆盖强制——服务端机械
	// 杀死同对异型冗余提议（57 条 depends_on 类型错配的根因通道），不依赖模型守纪律。
	derivedIndex := map[string]domain.ResourceRelation{}
	for _, edge := range deriveCloudRelations(resources).relations {
		derivedIndex[weavePairKey(edge.SourceResourceID, edge.TargetResourceID, edge.RelationType)] = edge
	}
	authoritativePairs := buildWeaveAuthoritativePairs(edgeIndex, derivedIndex)

	for _, batch := range batches {
		if ctx.Err() != nil {
			break
		}
		s.executeBatch(ctx, run, batch, resourceIndex, resources, edgeIndex, derivedIndex, authoritativePairs, candidateIndex, partitionNameCounts)
		// 逐批增量落库：崩溃时保留真实进展。
		if err := s.runs.Update(ctx, run); err != nil {
			log.Warn("topology weave run progress update failed", logger.Error(err), logger.String("run_id", run.RunID))
		}
	}
	s.finalizeRun(ctx, run, domain.WeaveRunStatusSuccess, "")
}

// executeBatch 执行单批：推理 → 解析 → 逐边验证定级 → 持久化。
// 解析/推理失败只计 batches_failed，不向批次写入任何边（批次级原子性）。
func (s *TopologyWeaveService) executeBatch(
	ctx context.Context,
	run *domain.TopologyWeaveRun,
	batch weaveBatch,
	resourceIndex map[string]domain.Resource,
	allResources []domain.Resource,
	edgeIndex map[string]domain.ResourceRelation,
	derivedIndex map[string]domain.ResourceRelation,
	authoritativePairs map[string]bool,
	candidateIndex map[string]*domain.DependencyCandidate,
	partitionNameCounts map[string]map[string]int,
) {
	log := logger.From(ctx)
	batchIDs := make(map[string]bool, len(batch.resources))
	for _, res := range batch.resources {
		batchIDs[res.ID] = true
	}
	edges := projectWeaveBatchEdges(edgeIndex, derivedIndex, batchIDs)
	candidates := filterWeaveBatchCandidates(candidateIndex, batchIDs)
	ambiguousNames := weaveBatchAmbiguousNames(batch, partitionNameCounts[batch.accountID+"\x00"+batch.region])

	result, err := s.model.CompleteWeave(ctx, weaveSystemPrompt, buildWeaveUserPrompt(batch.resources, edges, candidates, ambiguousNames))
	if err != nil {
		run.BatchesFailed++
		log.Warn("topology weave model invoke failed",
			logger.Error(err), logger.String("run_id", run.RunID),
			logger.String("account_id", batch.accountID), logger.String("region", batch.region))
		return
	}
	run.TokensUsed += result.Tokens
	if run.ProviderID == "" {
		run.ProviderID = result.ProviderID
		run.Model = result.Model
	}
	proposals, err := parseWeaveModelOutput(result.Content)
	if err != nil {
		run.BatchesFailed++
		log.Warn("topology weave model output invalid, batch dropped",
			logger.String("reason", err.Error()), logger.String("run_id", run.RunID),
			logger.String("account_id", batch.accountID), logger.String("region", batch.region))
		return
	}
	s.persistProposals(ctx, run, proposals, batchIDs, resourceIndex, allResources, edgeIndex, authoritativePairs, candidateIndex)
	run.BatchesCompleted++
}

// persistProposals 逐边语义校验、冲突判定、验证器定级与持久化。
func (s *TopologyWeaveService) persistProposals(
	ctx context.Context,
	run *domain.TopologyWeaveRun,
	proposals []WeaveModelEdge,
	batchIDs map[string]bool,
	resourceIndex map[string]domain.Resource,
	allResources []domain.Resource,
	edgeIndex map[string]domain.ResourceRelation,
	authoritativePairs map[string]bool,
	candidateIndex map[string]*domain.DependencyCandidate,
) {
	log := logger.From(ctx)
	seen := make(map[string]bool, len(proposals))
	for i, proposal := range proposals {
		if i >= weaveMaxOutputEdges {
			run.EdgesDroppedInvalid += len(proposals) - i
			break
		}
		if reason := validateWeaveModelEdge(proposal, batchIDs); reason != "" {
			run.EdgesDroppedInvalid++
			continue
		}
		source := strings.TrimSpace(proposal.Source)
		target := strings.TrimSpace(proposal.Target)
		relationType := strings.TrimSpace(proposal.Type)
		key := weavePairKey(source, target, relationType)
		if seen[key] {
			run.EdgesDroppedInvalid++
			continue
		}
		seen[key] = true
		// 冲突判定（ADR §3.2：manual/cloud_sync 权威更高，AI 边让步）：
		// 高权威边占据同 (source,target,type) → 让步跳过；已有 ai_weave 边 →
		// 重复提议不重写（原批次归属不变，W5 生命周期负责重验证/decay/刷新）。
		if existing, ok := edgeIndex[key]; ok {
			if existing.Origin == domain.RelationOriginAIWeave {
				run.EdgesAlreadyPresent++
			} else {
				run.EdgesConflictYield++
			}
			continue
		}
		// pair 级权威覆盖强制（W-fix-4b）：同 (source,target) 对已被权威边覆盖
		// （派生确定性事实/manual/verified 持久化边，任意可提议类型）时，任何异型
		// 提议都是冗余——平台类型代数中同一对资源只存在一种关系语义。
		// already_present 语义扩展登记：不再仅指"精确 triple 重提"，而是
		// "权威图已覆盖该关系未持久化"——精确重提与同对覆盖归并为同一系统响应。
		// 注意方向敏感：倒置 pair 是不同键，不覆盖（方向错误属 prompt 纪律面）。
		if authoritativePairs[weavePairOnlyKey(source, target)] {
			run.EdgesAlreadyPresent++
			continue
		}
		verdict := s.validateProposal(proposal, resourceIndex, allResources, candidateIndex)
		relation := buildWeaveRelation(run, proposal, verdict)
		if err := s.relations.Create(ctx, relation); err != nil {
			// DB 唯一冲突竞态（人工/同步并发写入同对）按让步计——唯一索引是
			// 冲突让步的兜底支点（W1 评审登记）；其余错误记日志不阻断批次。
			if err == domain.ErrAlreadyExists {
				run.EdgesConflictYield++
			} else {
				log.Warn("topology weave edge persist failed",
					logger.Error(err), logger.String("run_id", run.RunID))
			}
			continue
		}
		edgeIndex[key] = *relation
		if verdict.Strength == domain.WeaveVerdictVerified {
			authoritativePairs[weavePairOnlyKey(source, target)] = true
		}
		switch verdict.Strength {
		case domain.WeaveVerdictVerified:
			run.EdgesVerified++
		case domain.WeaveVerdictIndirect:
			run.EdgesInferred++
		default:
			run.EdgesHypothesis++
		}
	}
}

// validateProposal 对单条提议边运行 W2 验证器管道。
func (s *TopologyWeaveService) validateProposal(
	proposal WeaveModelEdge,
	resourceIndex map[string]domain.Resource,
	allResources []domain.Resource,
	candidateIndex map[string]*domain.DependencyCandidate,
) domain.WeavePipelineResult {
	source, sourceOK := resourceIndex[strings.TrimSpace(proposal.Source)]
	target, targetOK := resourceIndex[strings.TrimSpace(proposal.Target)]
	input := domain.WeaveValidationContext{
		Proposal: domain.WeaveEdgeProposal{
			SourceResourceID: strings.TrimSpace(proposal.Source),
			TargetResourceID: strings.TrimSpace(proposal.Target),
			RelationType:     strings.TrimSpace(proposal.Type),
		},
		RelatedResources: allResources,
	}
	if sourceOK {
		res := source
		input.Source = &res
	}
	if targetOK {
		res := target
		input.Target = &res
	}
	if candidate, ok := candidateIndex[weavePairKey(input.Proposal.SourceResourceID, input.Proposal.TargetResourceID, input.Proposal.RelationType)]; ok {
		input.DependencyCandidate = candidate
	}
	return domain.RunWeaveValidators(input, domain.DefaultWeaveValidators())
}

// buildWeaveRelation 按验证档位映射构造编织边实体。
func buildWeaveRelation(run *domain.TopologyWeaveRun, proposal WeaveModelEdge, verdict domain.WeavePipelineResult) *domain.ResourceRelation {
	tier := domain.WeaveTierHypothesis
	switch verdict.Strength {
	case domain.WeaveVerdictVerified:
		tier = domain.WeaveTierVerified
	case domain.WeaveVerdictIndirect:
		tier = domain.WeaveTierInferred
	}
	// 三档常量全覆盖，映射必然成功；失败兜底 T0 不虚高（W1 评审语义）。
	trustLevel, ok := domain.TrustLevelForWeaveTier(tier)
	if !ok {
		trustLevel = domain.TrustT0
	}
	now := time.Now().UTC()
	return &domain.ResourceRelation{
		ID:               uuid.NewString(),
		SourceResourceID: strings.TrimSpace(proposal.Source),
		TargetResourceID: strings.TrimSpace(proposal.Target),
		RelationType:     strings.TrimSpace(proposal.Type),
		Origin:           domain.RelationOriginAIWeave,
		TrustLevel:       trustLevel,
		EvidenceRefs:     append([]string(nil), verdict.EvidenceRefs...),
		Confidence:       proposal.Confidence,
		ReasoningSummary: proposal.Reasoning,
		AIRunID:          run.RunID,
		VerifiedAt:       &now,
	}
}

// finalizeRun 落终态并写汇总审计（ADR §3.5：输入规模、模型、token、产出分级统计）。
func (s *TopologyWeaveService) finalizeRun(ctx context.Context, run *domain.TopologyWeaveRun, status, message string) {
	now := s.now().UTC()
	run.Status = status
	run.FinishedAt = &now
	if message != "" {
		run.Message = message
	}
	if err := s.runs.Update(ctx, run); err != nil {
		logger.From(ctx).Warn("topology weave run finalize update failed",
			logger.Error(err), logger.String("run_id", run.RunID))
	}
	s.recordWeaveAudit(ctx, run)
}

// recordWeaveAudit 批次级汇总审计（不逐边写，防审计洪泛——边的溯源由 ai_run_id 承载）。
func (s *TopologyWeaveService) recordWeaveAudit(ctx context.Context, run *domain.TopologyWeaveRun) {
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "topology_weave_run",
		ResourceID:   run.RunID,
		Action:       AuditWeaveTopologyRun,
		UserID:       run.TriggeredBy,
		Payload: map[string]any{
			"trigger_type":          run.TriggerType,
			"status":                run.Status,
			"provider_id":           run.ProviderID,
			"model":                 run.Model,
			"resource_count":        run.ResourceCount,
			"batch_count":           run.BatchCount,
			"batches_completed":     run.BatchesCompleted,
			"batches_failed":        run.BatchesFailed,
			"batches_capped":        run.BatchesCapped,
			"tokens_used":           run.TokensUsed,
			"edges_verified":        run.EdgesVerified,
			"edges_inferred":        run.EdgesInferred,
			"edges_hypothesis":      run.EdgesHypothesis,
			"edges_dropped_invalid": run.EdgesDroppedInvalid,
			"edges_conflict_yield":  run.EdgesConflictYield,
			"edges_already_present": run.EdgesAlreadyPresent,
			"result":                run.Status,
		},
	})
}

// 索引同时服务 prompt 投影（防重复提议）与冲突判定（让步/重复计数）。
func (s *TopologyWeaveService) loadRelationIndex(ctx context.Context, resourceIndex map[string]domain.Resource) map[string]domain.ResourceRelation {
	out := make(map[string]domain.ResourceRelation)
	if len(resourceIndex) == 0 {
		return out
	}
	ids := make([]string, 0, len(resourceIndex))
	for id := range resourceIndex {
		ids = append(ids, id)
	}
	relations, err := s.relations.ListByResourceIDs(ctx, ids)
	if err != nil {
		// 装载失败降级为空索引：冲突判定退化为 DB 唯一索引兜底，
		// prompt 缺少既有边上下文——质量降级而非正确性错误，如实记日志。
		logger.From(ctx).Warn("topology weave load existing relations failed, degrade to empty index", logger.Error(err))
		return out
	}
	for _, relation := range relations {
		out[weavePairKey(relation.SourceResourceID, relation.TargetResourceID, relation.RelationType)] = relation
	}
	return out
}
