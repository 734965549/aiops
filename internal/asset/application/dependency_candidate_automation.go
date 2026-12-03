package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// AutoConfirmLowRiskPostgresCandidates 只确认已经被双模型共同引用的单证据、高置信 PG 依赖边。
// 它不扩大证据范围：候选边上的 evidence_id 必须同时被两个 accept 判断引用；其他边保持 proposed 人工确认。
// adr-cmdb-trust-provenance 决策 6：自动确认还需要边级 T3 独立证据（IP 精确关联或 trace span）；
// 纯名称类证据（postgres_session_*）永远保持 proposed，自动通道写入 origin=ai_auto 而非 manual。
func (s *DependencyCandidateService) AutoConfirmLowRiskPostgresCandidates(
	ctx context.Context,
	candidateIDs []string,
	actor Actor,
	citedEvidenceIDs []string,
	automationBatchID string,
) (confirmedCandidateIDs, createdRelationIDs []string, skipped int) {
	if s == nil || len(candidateIDs) == 0 || len(citedEvidenceIDs) == 0 {
		return nil, nil, len(candidateIDs)
	}
	cited := map[string]bool{}
	for _, id := range citedEvidenceIDs {
		id = strings.TrimSpace(id)
		if id != "" {
			cited[id] = true
		}
	}
	seenCandidate := map[string]bool{}
	for _, candidateID := range candidateIDs {
		candidateID = strings.TrimSpace(candidateID)
		if candidateID == "" || seenCandidate[candidateID] {
			skipped++
			continue
		}
		seenCandidate[candidateID] = true
		candidate, err := s.loadCandidate(ctx, candidateID)
		if err != nil || !isLowRiskAutoDependencyCandidate(candidate, cited) {
			skipped++
			if err != nil {
				logger.From(ctx).Warn("load auto dependency candidate failed", logger.String("candidate_id", candidateID), logger.Error(err))
			}
			continue
		}
		confirmed, err := s.confirmCandidateAuto(ctx, candidateID, actor, automationBatchID)
		if err != nil {
			skipped++
			logger.From(ctx).Warn("auto confirm dependency candidate failed", logger.String("candidate_id", candidateID), logger.Error(err))
			continue
		}
		confirmedCandidateIDs = append(confirmedCandidateIDs, candidateID)
		if confirmed != nil && confirmed.RelationCreated && confirmed.Relation != nil {
			createdRelationIDs = append(createdRelationIDs, confirmed.Relation.ID)
		}
	}
	return confirmedCandidateIDs, createdRelationIDs, skipped
}

func isLowRiskAutoDependencyCandidate(candidate *domain.DependencyCandidate, cited map[string]bool) bool {
	if candidate == nil || candidate.Status != domain.DependencyCandidateStatusProposed ||
		candidate.RelationType != domain.RelationDependsOn || candidate.Confidence != domain.DependencyConfidenceHigh ||
		len(candidate.EvidenceRefs) == 0 {
		return false
	}
	// 决策 6 门槛：必须存在边级 T3 独立证据（IP 精确关联 / trace server.address）。
	// 纯名称类证据不能证明网络依赖；在 IP 关联与 trace 证据落地前，自动确认不生效。
	t3Evidence := false
	for _, sourceType := range candidate.SourceTypes {
		if domain.IsDependencySourceT3(sourceType) {
			t3Evidence = true
			break
		}
	}
	if !t3Evidence {
		return false
	}
	for _, ref := range candidate.EvidenceRefs {
		if !cited[strings.TrimSpace(ref.EvidenceID)] {
			return false
		}
	}
	return true
}
