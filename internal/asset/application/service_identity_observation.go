package application

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

// SetServiceIdentityCandidateRepository 装配未解析服务身份的收录仓储；为空时保持 Slice 3 只发现依赖候选的行为。
func (s *DependencyCandidateService) SetServiceIdentityCandidateRepository(repo domain.ServiceIdentityCandidateRepository) {
	if s != nil {
		s.identities = repo
	}
}

// upsertServiceIdentityCandidate 收录目标 RDS 已解析但源服务身份未解析的 application_name。
// 返回 created/recorded；仓储未装配时 recorded=false，调用方不把它误计为更新。
func (s *DependencyCandidateService) upsertServiceIdentityCandidate(
	ctx context.Context,
	group postgresSessionGroup,
	target *domain.Resource,
	evidenceID string,
	observedAt time.Time,
) (bool, bool, error) {
	if s == nil || s.identities == nil || target == nil {
		return false, false, nil
	}
	identityName := strings.TrimSpace(group.appName)
	evidenceID = strings.TrimSpace(evidenceID)
	if identityName == "" || evidenceID == "" {
		return false, false, nil
	}
	ref := domain.ServiceIdentityEvidenceRef{
		EvidenceID: evidenceID, EvidenceType: "postgres_activity", ObservedAt: observedAt.Unix(),
		TargetResourceID: target.ID, TargetResourceName: topologyResourceName(*target),
		DatabaseNames: append([]string(nil), group.databaseNames...), SessionCount: group.sessionCount,
		ClientSubnets: append([]string(nil), group.clientSubnets...),
	}
	existing, err := s.identities.GetByName(ctx, identityName)
	if err != nil && !isDependencyCandidateNotFound(err) {
		return false, true, wrapAssetError(err, "load service identity candidate failed")
	}
	if existing != nil {
		beforeObservations := existing.ObservationCount
		if err := s.updateObservedServiceIdentity(ctx, existing, identityName, ref, observedAt); err != nil {
			return false, true, wrapAssetError(err, "update service identity candidate failed")
		}
		if beforeObservations < s.serviceIdentityAutomationThreshold() && existing.ObservationCount >= s.serviceIdentityAutomationThreshold() {
			s.triggerServiceIdentityAutomation(ctx, existing.ID)
		}
		return false, true, nil
	}

	candidate := &domain.ServiceIdentityCandidate{
		ID: s.newID(), IdentityName: identityName, Status: domain.ServiceIdentityStatusProposed,
	}
	candidate.Observe(ref, observedAt)
	if err := s.identities.Create(ctx, candidate); err != nil {
		if !errors.Is(err, domain.ErrAlreadyExists) {
			return false, true, wrapAssetError(err, "create service identity candidate failed")
		}
		existing, loadErr := s.identities.GetByName(ctx, identityName)
		if loadErr != nil {
			return false, true, wrapAssetError(loadErr, "load raced service identity candidate failed")
		}
		beforeObservations := existing.ObservationCount
		if err := s.updateObservedServiceIdentity(ctx, existing, identityName, ref, observedAt); err != nil {
			return false, true, wrapAssetError(err, "update raced service identity candidate failed")
		}
		if beforeObservations < s.serviceIdentityAutomationThreshold() && existing.ObservationCount >= s.serviceIdentityAutomationThreshold() {
			s.triggerServiceIdentityAutomation(ctx, existing.ID)
		}
		return false, true, nil
	}
	s.recordServiceIdentityAudit(ctx, candidate.ID, "", AuditProposeServiceIdentity, map[string]any{
		"identity_name": candidate.IdentityName, "target_resource_id": ref.TargetResourceID,
		"evidence_id": ref.EvidenceID, "result": "success",
	})
	// 新建候选先不立即调用模型；达到策略观测次数后的更新路径会触发，避免单条噪声造成双模型成本。
	return true, true, nil
}

func (s *DependencyCandidateService) updateObservedServiceIdentity(
	ctx context.Context,
	candidate *domain.ServiceIdentityCandidate,
	identityName string,
	ref domain.ServiceIdentityEvidenceRef,
	observedAt time.Time,
) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		candidate.Observe(ref, observedAt)
		if err = s.identities.Update(ctx, candidate); err == nil || !errors.Is(err, domain.ErrAlreadyExists) {
			return err
		}
		candidate, err = s.identities.GetByName(ctx, identityName)
		if err != nil {
			return err
		}
	}
	return err
}

func (s *DependencyCandidateService) recordServiceIdentityAudit(ctx context.Context, identityID, userID string, action AuditAction, payload map[string]any) {
	if s == nil || s.audit == nil {
		return
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "service_identity_candidate", ResourceID: identityID,
		Action: action, UserID: userID, Payload: payload,
	})
}

func (s *DependencyCandidateService) triggerServiceIdentityAutomation(ctx context.Context, identityID string) {
	if s == nil || s.automationTrigger == nil || strings.TrimSpace(identityID) == "" {
		return
	}
	trigger := s.automationTrigger
	go trigger(context.WithoutCancel(ctx), identityID)
}
