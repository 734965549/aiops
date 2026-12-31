package application

import (
	"context"
	"strings"
	"time"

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

// ObservedT3AutoConfirmSummary 是一次观测型自动确认的汇总。
type ObservedT3AutoConfirmSummary struct {
	Confirmed        int
	RelationsCreated int
	Skipped          int
	ConfirmedIDs     []string
}

// AutoConfirmObservedDependencies 自动确认满足观测门槛的 T3 依赖候选（步骤 14.2 规则）：
//   - 候选为 proposed / high / depends_on，且含边级 T3 证据源（trace_server_address / client_ip_exact_match）；
//   - 至少 2 轮不同证据观测且按轮次时间计算的首尾间隔超过 minInterval（默认 1 小时）；
//   - 两端资源存在且非 stale、非自环；
//   - 仅扫描 proposed 集合：人工拒绝过（rejected）的候选永不自动确认，confirmed 不重复处理。
//
// 自动确认写入 origin=ai_auto、trust_level 按证据源推导（T3），可查看依据也可撤销。
func (s *DependencyCandidateService) AutoConfirmObservedDependencies(ctx context.Context, actor Actor, minInterval time.Duration) ObservedT3AutoConfirmSummary {
	summary := ObservedT3AutoConfirmSummary{}
	if s == nil || s.candidates == nil || s.resources == nil {
		return summary
	}
	if minInterval <= 0 {
		minInterval = time.Hour
	}
	const pageSize = 200
	offset := 0
	for {
		rows, total, err := s.candidates.List(ctx, domain.DependencyCandidateFilter{
			Status: domain.DependencyCandidateStatusProposed, Limit: pageSize, Offset: offset,
		})
		if err != nil {
			logger.From(ctx).Warn("list dependency candidates for auto confirm failed", logger.Error(err))
			break
		}
		if len(rows) == 0 {
			break
		}
		for i := range rows {
			candidate := rows[i]
			if !isObservedT3AutoConfirmEligible(&candidate, minInterval) {
				summary.Skipped++
				continue
			}
			source, sourceErr := s.resources.GetByID(ctx, candidate.SourceResourceID)
			if sourceErr != nil || source == nil || !isActiveDependencyResource(*source) {
				summary.Skipped++
				continue
			}
			target, targetErr := s.resources.GetByID(ctx, candidate.TargetResourceID)
			if targetErr != nil || target == nil || !isActiveDependencyResource(*target) {
				summary.Skipped++
				continue
			}
			if source.ID == target.ID {
				summary.Skipped++
				continue
			}
			confirmed, confirmErr := s.confirmCandidateAuto(ctx, candidate.ID, actor, "observed-t3-auto")
			if confirmErr != nil {
				summary.Skipped++
				logger.From(ctx).Warn("observed t3 auto confirm failed",
					logger.String("candidate_id", candidate.ID), logger.Error(confirmErr))
				continue
			}
			summary.Confirmed++
			summary.ConfirmedIDs = append(summary.ConfirmedIDs, candidate.ID)
			if confirmed != nil && confirmed.RelationCreated {
				summary.RelationsCreated++
			}
		}
		offset += len(rows)
		if len(rows) < pageSize || int64(offset) >= total {
			break
		}
	}
	return summary
}

// isObservedT3AutoConfirmEligible 判定候选是否满足观测型自动确认门槛（纯函数，便于测试钉扎）。
func isObservedT3AutoConfirmEligible(candidate *domain.DependencyCandidate, minInterval time.Duration) bool {
	if candidate == nil || candidate.Status != domain.DependencyCandidateStatusProposed ||
		candidate.RelationType != domain.RelationDependsOn || candidate.Confidence != domain.DependencyConfidenceHigh {
		return false
	}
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
	rounds := map[string]int64{}
	for _, ref := range candidate.EvidenceRefs {
		evidenceID := strings.TrimSpace(ref.EvidenceID)
		if evidenceID == "" || ref.ObservedAt <= 0 {
			continue
		}
		rounds[evidenceID] = ref.ObservedAt
	}
	if len(rounds) < 2 {
		return false
	}
	var minObserved, maxObserved int64
	for _, observedAt := range rounds {
		if minObserved == 0 || observedAt < minObserved {
			minObserved = observedAt
		}
		if observedAt > maxObserved {
			maxObserved = observedAt
		}
	}
	return maxObserved-minObserved > int64(minInterval.Seconds())
}
