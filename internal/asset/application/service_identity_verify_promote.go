package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// ServiceInventoryItem 是观测后端真实有数据的一个 service.name。
type ServiceInventoryItem struct {
	Name       string
	AccountID  string
	EntryCount int
}

// ServiceInventoryScanner 由观测适配层实现：扫描观测后端真实服务清单（SigNoz 等）。
type ServiceInventoryScanner interface {
	ScanServiceNames(ctx context.Context) ([]ServiceInventoryItem, error)
}

// ServiceIdentityPromotionExecutor 在单事务内完成验证提升：别名层迁移、资源验证标记与候选快照。
type ServiceIdentityPromotionExecutor interface {
	PromoteVerificationAtomic(ctx context.Context, input ServiceIdentityPromotionAtomicInput) (*ServiceIdentityPromotionAtomicResult, error)
}

type ServiceIdentityPromotionAtomicInput struct {
	IdentityID         string
	VerificationSource string
	VerifiedAt         time.Time
	Verification       *domain.ServiceIdentityVerificationSnapshot
}

type ServiceIdentityPromotionAtomicResult struct {
	Identity        domain.ServiceIdentityCandidate
	Application     domain.Application
	Resource        domain.Resource
	AlreadyVerified bool
}

// ServiceIdentityVerificationResult 是一次手动/扫描触发验证的结果。
type ServiceIdentityVerificationResult struct {
	Identity     *ServiceIdentityCandidateDTO        `json:"identity"`
	Verification *ServiceIdentityIndependentEvidence `json:"verification"`
	Promoted     bool                                `json:"promoted"`
}

// SetPromotionExecutor 装配验证提升事务执行器；为空时验证只记录快照，不改写资产。
func (s *ServiceIdentityCandidateService) SetPromotionExecutor(executor ServiceIdentityPromotionExecutor) {
	if s != nil {
		s.promotionExecutor = executor
	}
}

// SetAutomationTrigger 装配自动判定触发器（与依赖发现共用同一装配入口）。
func (s *ServiceIdentityCandidateService) SetAutomationTrigger(trigger func(ctx context.Context, identityID string)) {
	if s != nil {
		s.automationTrigger = trigger
	}
}

// VerifyCandidate 实时查询独立证据验证身份；已登记且命中时执行别名/资源提升。
// 验证只提升不降级：时点性无数据不代表身份失效，避免验证状态抖动。
func (s *ServiceIdentityCandidateService) VerifyCandidate(ctx context.Context, id string, actor Actor) (*ServiceIdentityVerificationResult, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if s.verifier == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "service identity verifier is not enabled")
	}
	identity, err := s.loadIdentity(ctx, id)
	if err != nil {
		return nil, err
	}
	evidence, verifyErr := s.verifier.VerifyServiceName(ctx, identity.IdentityName)
	if verifyErr != nil || evidence == nil {
		evidence = &ServiceIdentityIndependentEvidence{Source: "composite", ServiceName: identity.IdentityName, Warning: "verification_error"}
	}
	now := s.now().UTC()
	snapshot := verificationSnapshotFromEvidence(evidence, now)
	promoted := false
	if identity.Status == domain.ServiceIdentityStatusRegistered && evidence.Matched && s.promotionExecutor != nil {
		out, err := s.promotionExecutor.PromoteVerificationAtomic(ctx, ServiceIdentityPromotionAtomicInput{
			IdentityID: identity.ID, VerificationSource: verificationRegistrationSource(evidence),
			VerifiedAt: now, Verification: snapshot,
		})
		if err != nil {
			return nil, wrapServiceIdentityError(err, "promote service identity verification failed")
		}
		identity = &out.Identity
		promoted = !out.AlreadyVerified
		if promoted {
			s.recordIdentityAudit(ctx, identity.ID, actor.UserID, AuditPromoteServiceIdentity, map[string]any{
				"identity_name": identity.IdentityName, "verification_source": out.Resource.VerificationSource,
				"application_id": out.Application.ID, "resource_id": out.Resource.ID, "result": "success",
			})
		}
	} else {
		updated, err := s.persistVerificationSnapshot(ctx, identity, snapshot)
		if err != nil {
			return nil, err
		}
		identity = updated
	}
	dto := s.toIdentityDTO(ctx, identity)
	return &ServiceIdentityVerificationResult{Identity: &dto, Verification: evidence, Promoted: promoted}, nil
}

// persistVerificationSnapshot 用乐观锁重试写入候选的最近验证快照。
func (s *ServiceIdentityCandidateService) persistVerificationSnapshot(ctx context.Context, identity *domain.ServiceIdentityCandidate, snapshot *domain.ServiceIdentityVerificationSnapshot) (*domain.ServiceIdentityCandidate, error) {
	current := identity
	for attempt := 0; attempt < 3; attempt++ {
		current.LastVerification = snapshot
		if err := s.identities.Update(ctx, current); err == nil {
			return current, nil
		}
		reloaded, err := s.identities.GetByID(ctx, current.ID)
		if err != nil {
			return nil, wrapAssetError(err, "reload service identity candidate failed")
		}
		current = reloaded
	}
	return nil, apperr.New(apperr.CodeInternal, "persist verification snapshot conflict")
}

// ServiceInventoryDiscoveryResult 汇总一次观测清单扫描的处理结果。
type ServiceInventoryDiscoveryResult struct {
	Scanned             int      `json:"scanned"`
	CandidatesCreated   int      `json:"candidates_created"`
	CandidatesUpdated   int      `json:"candidates_updated"`
	AlreadyResolved     int      `json:"already_resolved"`
	Promoted            int      `json:"promoted"`
	PromotedIdentityIDs []string `json:"promoted_identity_ids,omitempty"`
	Skipped             int      `json:"skipped"`
}

// DiscoverServiceInventory 扫描观测后端真实服务清单：
// 未解析的服务名收录为身份候选；已登记未验证的身份命中清单时执行提升（强独立证据）。
func (s *ServiceIdentityCandidateService) DiscoverServiceInventory(ctx context.Context, actor Actor) (*ServiceInventoryDiscoveryResult, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if s.inventoryScanner == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "service inventory scanner is not enabled")
	}
	items, err := s.inventoryScanner.ScanServiceNames(ctx)
	if err != nil {
		return nil, wrapAssetError(err, "scan service inventory failed")
	}
	result := &ServiceInventoryDiscoveryResult{Scanned: len(items)}
	if len(items) == 0 {
		return result, nil
	}
	apps, err := s.apps.List(ctx)
	if err != nil {
		return nil, wrapAssetError(err, "list applications failed")
	}
	names := make([]string, 0, len(items))
	for _, item := range items {
		if name := strings.TrimSpace(item.Name); name != "" {
			names = append(names, name)
		}
	}
	exactRows, err := s.resources.ListByExactNames(ctx, names)
	if err != nil {
		return nil, wrapAssetError(err, "list exact named resources failed")
	}
	now := s.now().UTC()
	for _, item := range items {
		name := strings.TrimSpace(item.Name)
		if name == "" || len([]rune(name)) > 128 {
			result.Skipped++
			continue
		}
		// 提升判定必须先于 resolvable 短路（批次 L11b，203 实测缺陷）：
		// 已登记未验证身份的别名在 unverified_service_names、资源与身份同名，
		// resolvable 会把它们一律当作「已解析」跳过——若先判 resolvable，
		// 正常登记路径产生的未验证身份永远走不到提升，promoted 恒为 0。
		// 清单命中本身即独立证据，先尝试提升；未命中提升条件
		// （未登记/已验证/执行器未装配）再落入既有解析判定。
		promoted, identityID, err := s.promoteRegisteredIdentityFromInventory(ctx, name, item, now, actor)
		if err != nil {
			return result, err
		}
		if promoted {
			result.Promoted++
			result.PromotedIdentityIDs = append(result.PromotedIdentityIDs, identityID)
			continue
		}
		if serviceInventoryResolvable(name, apps, exactRows) {
			result.AlreadyResolved++
			continue
		}
		created, err := s.upsertInventoryIdentityCandidate(ctx, item, now)
		if err != nil {
			return result, err
		}
		if created {
			result.CandidatesCreated++
		} else {
			result.CandidatesUpdated++
		}
	}
	return result, nil
}

// serviceInventoryResolvable 判断服务名是否已能解析到 CMDB 资产（资源名/已验证或未验证别名/应用名）。
func serviceInventoryResolvable(name string, apps []domain.Application, exactRows []domain.Resource) bool {
	for _, row := range exactRows {
		if row.Name == name && row.SyncStatus != domain.SyncStatusStale {
			return true
		}
	}
	for _, app := range apps {
		if strings.HasPrefix(app.ID, "cloud-") {
			continue
		}
		if app.Name == name {
			return true
		}
		for _, alias := range domain.NormalizeObservabilityServiceNames(app.ObservabilityServiceNames) {
			if alias == name {
				return true
			}
		}
		for _, alias := range domain.NormalizeObservabilityServiceNames(app.UnverifiedServiceNames) {
			if alias == name {
				return true
			}
		}
	}
	return false
}

// upsertInventoryIdentityCandidate 收录/更新清单扫描发现的身份候选；返回是否新建。
func (s *ServiceIdentityCandidateService) upsertInventoryIdentityCandidate(ctx context.Context, item ServiceInventoryItem, observedAt time.Time) (bool, error) {
	name := strings.TrimSpace(item.Name)
	day := observedAt.UTC().Format("20060102")
	ref := domain.ServiceIdentityEvidenceRef{
		EvidenceID:   "signoz-inventory/" + strings.TrimSpace(item.AccountID) + "/" + day,
		EvidenceType: "signoz_service_inventory", ObservedAt: observedAt.Unix(),
	}
	existing, err := s.identities.GetByName(ctx, name)
	if err != nil && !isDependencyCandidateNotFound(err) {
		return false, wrapAssetError(err, "load service identity candidate failed")
	}
	if existing != nil {
		before := existing.ObservationCount
		if err := s.updateIdentityObservation(ctx, existing, ref, observedAt); err != nil {
			return false, err
		}
		s.maybeTriggerAutomation(ctx, before, existing)
		return false, nil
	}
	candidate := &domain.ServiceIdentityCandidate{
		ID: s.newID(), IdentityName: name, Status: domain.ServiceIdentityStatusProposed,
	}
	candidate.Observe(ref, observedAt)
	if err := s.identities.Create(ctx, candidate); err != nil {
		// 并发收录时退化到更新路径。
		existing, loadErr := s.identities.GetByName(ctx, name)
		if loadErr != nil {
			return false, wrapAssetError(err, "create service identity candidate failed")
		}
		before := existing.ObservationCount
		if err := s.updateIdentityObservation(ctx, existing, ref, observedAt); err != nil {
			return false, err
		}
		s.maybeTriggerAutomation(ctx, before, existing)
		return false, nil
	}
	s.recordIdentityAudit(ctx, candidate.ID, "", AuditProposeServiceIdentity, map[string]any{
		"identity_name": candidate.IdentityName, "evidence_type": ref.EvidenceType,
		"evidence_id": ref.EvidenceID, "result": "success",
	})
	return true, nil
}

func (s *ServiceIdentityCandidateService) updateIdentityObservation(ctx context.Context, candidate *domain.ServiceIdentityCandidate, ref domain.ServiceIdentityEvidenceRef, observedAt time.Time) error {
	current := candidate
	for attempt := 0; attempt < 3; attempt++ {
		current.Observe(ref, observedAt)
		if err := s.identities.Update(ctx, current); err == nil {
			return nil
		}
		reloaded, err := s.identities.GetByName(ctx, candidate.IdentityName)
		if err != nil {
			return wrapAssetError(err, "reload service identity candidate failed")
		}
		current = reloaded
	}
	return apperr.New(apperr.CodeInternal, "update service identity observation conflict")
}

func (s *ServiceIdentityCandidateService) maybeTriggerAutomation(ctx context.Context, beforeObservations int, candidate *domain.ServiceIdentityCandidate) {
	if s.automationTrigger == nil || candidate == nil {
		return
	}
	threshold := serviceIdentityAutomationMinObserved
	if candidate.ObservationCount < threshold || candidate.ObservationCount <= beforeObservations {
		return
	}
	// adr-cmdb-trust-provenance 决策 6：不再只在首次跨过阈值时触发一次。
	// 首次触发后若因第二证据缺失进入 manual_required，当第二证据源可用
	// （SigNoz 清单扫描命中、新 PG 观测到达）时会走到本钩子，此时候选仍是
	// proposed 且有新观测，即自动重判。重判在第二证据缺失时只产生一次验证
	// 查询、不调用模型，成本有界；已登记/已忽略身份不重判。
	if candidate.Status != domain.ServiceIdentityStatusProposed {
		return
	}
	trigger := s.automationTrigger
	go trigger(context.WithoutCancel(ctx), candidate.ID)
}

// promoteRegisteredIdentityFromInventory 清单命中已登记身份时执行验证提升；返回是否发生提升。
func (s *ServiceIdentityCandidateService) promoteRegisteredIdentityFromInventory(ctx context.Context, name string, item ServiceInventoryItem, now time.Time, actor Actor) (bool, string, error) {
	if s.promotionExecutor == nil {
		return false, "", nil
	}
	identity, err := s.identities.GetByName(ctx, name)
	if err != nil || identity == nil || identity.Status != domain.ServiceIdentityStatusRegistered {
		return false, "", nil
	}
	resource, err := s.resources.GetByID(ctx, identity.RegisteredResourceID)
	if err != nil || resource == nil || resource.Verified {
		return false, "", nil
	}
	evidence := &ServiceIdentityIndependentEvidence{
		Source: "signoz_service_inventory", Matched: true, ServiceName: name,
		AccountID: strings.TrimSpace(item.AccountID), EntryCount: item.EntryCount,
	}
	out, err := s.promotionExecutor.PromoteVerificationAtomic(ctx, ServiceIdentityPromotionAtomicInput{
		IdentityID: identity.ID, VerificationSource: "signoz_service_inventory",
		VerifiedAt: now, Verification: verificationSnapshotFromEvidence(evidence, now),
	})
	if err != nil {
		return false, "", wrapServiceIdentityError(err, "promote service identity from inventory failed")
	}
	if out.AlreadyVerified {
		return false, "", nil
	}
	s.recordIdentityAudit(ctx, identity.ID, actor.UserID, AuditPromoteServiceIdentity, map[string]any{
		"identity_name": identity.IdentityName, "verification_source": "signoz_service_inventory",
		"application_id": out.Application.ID, "resource_id": out.Resource.ID, "result": "success",
	})
	return true, identity.ID, nil
}
