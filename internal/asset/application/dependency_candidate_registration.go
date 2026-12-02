package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/734965549/aiops/pkg/logger"
)

// GeneratePostgresCandidatesForIdentity 在服务身份登记后回放候选中已保存的目标证据。
// 生成是事务后的 best-effort 补充：单目标删除、stale、已有手工边或仓储失败都只计入 skipped，不回滚登记。
func (s *DependencyCandidateService) GeneratePostgresCandidatesForIdentity(
	ctx context.Context,
	identityName string,
	resource domain.Resource,
	refs []domain.ServiceIdentityEvidenceRef,
) DependencyPlaybackResult {
	result := DependencyPlaybackResult{}
	if s == nil || s.resources == nil || s.relations == nil || s.candidates == nil || resource.ID == "" {
		result.Skipped = len(refs)
		return result
	}
	identityName = strings.TrimSpace(identityName)
	seen := map[string]bool{}
	for _, ref := range refs {
		targetID := strings.TrimSpace(ref.TargetResourceID)
		evidenceID := strings.TrimSpace(ref.EvidenceID)
		key := targetID + "\x00" + evidenceID
		if targetID == "" || evidenceID == "" || seen[key] {
			result.Skipped++
			continue
		}
		seen[key] = true
		target, err := s.resources.GetByID(ctx, targetID)
		if err != nil || target == nil {
			result.Skipped++
			if err != nil && !isDependencyCandidateNotFound(err) {
				logger.From(ctx).Warn("load registered identity dependency target failed", logger.String("target_resource_id", targetID), logger.Error(err))
			}
			continue
		}
		if target.SyncStatus == domain.SyncStatusStale || target.ID == resource.ID {
			result.Skipped++
			continue
		}
		exists, err := s.manualDependencyExists(ctx, resource.ID, target.ID)
		if err != nil {
			result.Skipped++
			logger.From(ctx).Warn("check registered identity manual dependency failed", logger.String("target_resource_id", targetID), logger.Error(err))
			continue
		}
		if exists {
			result.Skipped++
			continue
		}
		observedAt := time.Unix(ref.ObservedAt, 0).UTC()
		if ref.ObservedAt <= 0 {
			observedAt = s.now().UTC()
		}
		sourceType := domain.DependencySourcePostgresServiceAlias
		if resource.Name == identityName {
			sourceType = domain.DependencySourcePostgresResourceName
		}
		resolution := &dependencySourceResolution{
			resource: resource, sourceType: sourceType, baseConfidence: domain.DependencyConfidenceHigh,
		}
		depRef := domain.DependencyEvidenceRef{
			EvidenceID: evidenceID, EvidenceType: ref.EvidenceType, ObservedAt: ref.ObservedAt,
			ApplicationName: identityName, DatabaseNames: append([]string(nil), ref.DatabaseNames...),
			SessionCount: ref.SessionCount,
		}
		made, err := s.upsertPostgresCandidate(ctx, resolution, target.ID, depRef, observedAt)
		if err != nil {
			result.Skipped++
			logger.From(ctx).Warn("generate registered identity dependency candidate failed", logger.String("target_resource_id", targetID), logger.Error(err))
			continue
		}
		if made {
			result.Created++
			if candidate, loadErr := s.candidates.GetByPair(ctx, resource.ID, target.ID, domain.RelationDependsOn); loadErr == nil && candidate != nil {
				result.CandidateIDs = append(result.CandidateIDs, candidate.ID)
			}
		}
	}
	return result
}
