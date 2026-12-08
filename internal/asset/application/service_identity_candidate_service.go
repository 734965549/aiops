package application

import (
	"context"
	"strings"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
)

type serviceIdentityDependencyGenerator interface {
	GeneratePostgresCandidatesForIdentity(ctx context.Context, identityName string, resource domain.Resource, refs []domain.ServiceIdentityEvidenceRef) DependencyPlaybackResult
	AutoConfirmLowRiskPostgresCandidates(ctx context.Context, candidateIDs []string, actor Actor, citedEvidenceIDs []string, automationBatchID string) (confirmedCandidateIDs, createdRelationIDs []string, skipped int)
}

// ServiceIdentityRegistrationExecutor 在单事务内完成身份状态、应用别名与源资源物化。
type ServiceIdentityRegistrationExecutor interface {
	RegisterAtomic(ctx context.Context, input ServiceIdentityRegistrationAtomicInput) (*ServiceIdentityRegistrationAtomicResult, error)
}

type ServiceIdentityRegistrationAtomicInput struct {
	IdentityID       string
	IdentityName     string
	ApplicationID    string
	ApplicationName  string
	NewApplicationID string
	ResourceID       string
	ResourceName     string
	ResourceType     string
	AutoCreated      bool
	RegisteredBy     string
	RegisteredAt     time.Time
	// Verified/VerificationSource 由登记时的第二证据验证决定；
	// 未验证时别名写入 unverified 层，资源 verified=false。
	Verified           bool
	VerificationSource string
	Verification       *domain.ServiceIdentityVerificationSnapshot
}

type ServiceIdentityRegistrationAtomicResult struct {
	Identity          domain.ServiceIdentityCandidate
	Application       domain.Application
	Resource          domain.Resource
	AlreadyRegistered bool
}

// ServiceIdentityCandidateService 管理证据驱动的服务身份候选及其人工登记/忽略生命周期。
type ServiceIdentityCandidateService struct {
	apps                 domain.ApplicationRepository
	resources            domain.ResourceRepository
	identities           domain.ServiceIdentityCandidateRepository
	registrationExecutor ServiceIdentityRegistrationExecutor
	dependencyGenerator  serviceIdentityDependencyGenerator
	verifier             ServiceIdentityEvidenceVerifier
	inventoryScanner     ServiceInventoryScanner
	promotionExecutor    ServiceIdentityPromotionExecutor
	automationTrigger    func(context.Context, string)
	audit                AuditRecorder
	now                  func() time.Time
	newID                func() string
}

// SetVerifier 装配身份第二证据组合验证器；为空时登记一律降级为未验证。
func (s *ServiceIdentityCandidateService) SetVerifier(verifier ServiceIdentityEvidenceVerifier) {
	if s != nil {
		s.verifier = verifier
	}
}

// SetInventoryScanner 装配观测后端服务清单扫描器；为空时清单发现能力关闭。
func (s *ServiceIdentityCandidateService) SetInventoryScanner(scanner ServiceInventoryScanner) {
	if s != nil {
		s.inventoryScanner = scanner
	}
}

func NewServiceIdentityCandidateService(
	apps domain.ApplicationRepository,
	resources domain.ResourceRepository,
	identities domain.ServiceIdentityCandidateRepository,
	executor ServiceIdentityRegistrationExecutor,
	audit AuditRecorder,
	generators ...serviceIdentityDependencyGenerator,
) *ServiceIdentityCandidateService {
	if audit == nil {
		audit = NoopAuditRecorder{}
	}
	svc := &ServiceIdentityCandidateService{
		apps: apps, resources: resources, identities: identities, registrationExecutor: executor, audit: audit,
		now: time.Now, newID: func() string { return uuid.NewString() },
	}
	if len(generators) > 0 {
		svc.dependencyGenerator = generators[0]
	}
	return svc
}

type ListServiceIdentityCandidatesQuery struct {
	Status   string
	Keyword  string
	Page     int
	PageSize int
}

type ServiceIdentityCandidateDTO struct {
	IdentityID                string                                      `json:"identity_id"`
	IdentityName              string                                      `json:"identity_name"`
	Status                    string                                      `json:"status"`
	EvidenceRefs              []domain.ServiceIdentityEvidenceRef         `json:"evidence_refs"`
	LastVerification          *domain.ServiceIdentityVerificationSnapshot `json:"last_verification,omitempty"`
	ClientSubnets             []string                                    `json:"client_subnets,omitempty"`
	FirstSeenAt               int64                                       `json:"first_seen_at"`
	LastSeenAt                int64                                       `json:"last_seen_at"`
	ObservationCount          int                                         `json:"observation_count"`
	RegisteredApplicationID   string                                      `json:"registered_application_id,omitempty"`
	RegisteredApplicationName string                                      `json:"registered_application_name,omitempty"`
	RegisteredResourceID      string                                      `json:"registered_resource_id,omitempty"`
	RegisteredResourceName    string                                      `json:"registered_resource_name,omitempty"`
	RegisteredBy              string                                      `json:"registered_by,omitempty"`
	RegisteredAt              int64                                       `json:"registered_at,omitempty"`
	IgnoredBy                 string                                      `json:"ignored_by,omitempty"`
	IgnoredAt                 int64                                       `json:"ignored_at,omitempty"`
	IgnoreReason              string                                      `json:"ignore_reason,omitempty"`
	CreatedAt                 int64                                       `json:"created_at"`
	UpdatedAt                 int64                                       `json:"updated_at"`
}

type RegisterServiceIdentityInput struct {
	ApplicationID   string `json:"application_id"`
	ApplicationName string `json:"application_name"`
	ResourceName    string `json:"resource_name"`
	ResourceType    string `json:"resource_type"`
	// AutoCreated 只允许内部自动化链路设置；json:"-" 防止 API 调用方伪造自动产物标记。
	AutoCreated bool `json:"-"`
	// PreVerifiedEvidence 只允许内部自动化链路设置；json:"-" 防止 API 调用方伪造验证结果。
	PreVerifiedEvidence *ServiceIdentityIndependentEvidence `json:"-"`
}

type RegisterServiceIdentityResult struct {
	Identity          *ServiceIdentityCandidateDTO `json:"identity"`
	Application       *ApplicationDTO              `json:"application"`
	Resource          *ResourceDTO                 `json:"resource"`
	CandidatesCreated int                          `json:"candidates_created"`
	CandidatesSkipped int                          `json:"candidates_skipped"`
	CandidateIDs      []string                     `json:"candidate_ids,omitempty"`
	AlreadyRegistered bool                         `json:"already_registered"`
	// Verified 表示登记时身份已被独立证据 corroborate；false 时别名只写入未验证层。
	Verified           bool   `json:"verified"`
	VerificationSource string `json:"verification_source,omitempty"`
	TrustWarning       string `json:"trust_warning,omitempty"`
}

type DependencyPlaybackResult struct {
	Created      int
	Skipped      int
	CandidateIDs []string
}

func (s *ServiceIdentityCandidateService) ready() error {
	if s == nil || s.apps == nil || s.resources == nil || s.identities == nil {
		return apperr.New(apperr.CodeUnavailable, "service identity candidate service is not enabled")
	}
	return nil
}

func (s *ServiceIdentityCandidateService) ListCandidates(ctx context.Context, q ListServiceIdentityCandidatesQuery) ([]ServiceIdentityCandidateDTO, int64, error) {
	if err := s.ready(); err != nil {
		return nil, 0, err
	}
	q.Status = strings.TrimSpace(q.Status)
	if q.Status != "" && !domain.IsServiceIdentityStatus(q.Status) {
		return nil, 0, apperr.New(apperr.CodeInvalidArgument, "invalid status")
	}
	page, pageSize := normalizeAssetPage(q.Page, q.PageSize)
	rows, total, err := s.identities.List(ctx, domain.ServiceIdentityCandidateFilter{
		Status: q.Status, Keyword: strings.TrimSpace(q.Keyword), Limit: pageSize, Offset: (page - 1) * pageSize,
	})
	if err != nil {
		return nil, 0, wrapAssetError(err, "list service identity candidates failed")
	}
	out := make([]ServiceIdentityCandidateDTO, 0, len(rows))
	for i := range rows {
		out = append(out, s.toIdentityDTO(ctx, &rows[i]))
	}
	return out, total, nil
}

func (s *ServiceIdentityCandidateService) IgnoreCandidate(ctx context.Context, id string, actor Actor, reason string) (*ServiceIdentityCandidateDTO, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	identity, err := s.loadIdentity(ctx, id)
	if err != nil {
		return nil, err
	}
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) > 256 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "reason must be at most 256 characters")
	}
	if identity.Status == domain.ServiceIdentityStatusRegistered {
		return nil, apperr.New(apperr.CodeFailedPrecondition, "registered service identity cannot be ignored")
	}
	if identity.Status != domain.ServiceIdentityStatusIgnored {
		now := s.now().UTC()
		identity.Status = domain.ServiceIdentityStatusIgnored
		identity.IgnoredBy = strings.TrimSpace(actor.UserID)
		identity.IgnoredAt = &now
		identity.IgnoreReason = reason
		if err := s.identities.Update(ctx, identity); err != nil {
			return nil, wrapAssetError(err, "update service identity candidate failed")
		}
		s.recordIdentityAudit(ctx, identity.ID, actor.UserID, AuditIgnoreServiceIdentity, map[string]any{
			"identity_name": identity.IdentityName, "reason": reason, "result": "success",
		})
	}
	dto := s.toIdentityDTO(ctx, identity)
	return &dto, nil
}

func (s *ServiceIdentityCandidateService) loadIdentity(ctx context.Context, id string) (*domain.ServiceIdentityCandidate, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, apperr.New(apperr.CodeInvalidArgument, "identity_id is required")
	}
	identity, err := s.identities.GetByID(ctx, id)
	if err != nil {
		return nil, wrapAssetError(err, "load service identity candidate failed")
	}
	return identity, nil
}

func (s *ServiceIdentityCandidateService) toIdentityDTO(ctx context.Context, identity *domain.ServiceIdentityCandidate) ServiceIdentityCandidateDTO {
	dto := ServiceIdentityCandidateDTO{
		IdentityID: identity.ID, IdentityName: identity.IdentityName, Status: identity.Status,
		EvidenceRefs: append([]domain.ServiceIdentityEvidenceRef(nil), identity.EvidenceRefs...),
		FirstSeenAt:  identity.FirstSeenAt.Unix(), LastSeenAt: identity.LastSeenAt.Unix(),
		ObservationCount:        identity.ObservationCount,
		RegisteredApplicationID: identity.RegisteredApplicationID,
		RegisteredResourceID:    identity.RegisteredResourceID,
		RegisteredBy:            identity.RegisteredBy,
		IgnoredBy:               identity.IgnoredBy,
		IgnoreReason:            identity.IgnoreReason,
		LastVerification:        identity.LastVerification,
		ClientSubnets:           collectServiceIdentityClientSubnets(identity.EvidenceRefs),
		CreatedAt:               identity.CreatedAt.Unix(),
		UpdatedAt:               identity.UpdatedAt.Unix(),
	}
	if identity.RegisteredAt != nil {
		dto.RegisteredAt = identity.RegisteredAt.Unix()
	}
	if identity.IgnoredAt != nil {
		dto.IgnoredAt = identity.IgnoredAt.Unix()
	}
	if identity.RegisteredApplicationID != "" {
		if app, err := s.apps.GetByID(ctx, identity.RegisteredApplicationID); err == nil && app != nil {
			dto.RegisteredApplicationName = app.Name
		}
	}
	if identity.RegisteredResourceID != "" {
		if resource, err := s.resources.GetByID(ctx, identity.RegisteredResourceID); err == nil && resource != nil {
			dto.RegisteredResourceName = topologyResourceName(*resource)
		}
	}
	return dto
}

func serviceIdentityDTOFromArtifacts(identity *domain.ServiceIdentityCandidate, app domain.Application, resource domain.Resource) ServiceIdentityCandidateDTO {
	dto := ServiceIdentityCandidateDTO{
		IdentityID: identity.ID, IdentityName: identity.IdentityName, Status: identity.Status,
		EvidenceRefs: append([]domain.ServiceIdentityEvidenceRef(nil), identity.EvidenceRefs...),
		FirstSeenAt:  identity.FirstSeenAt.Unix(), LastSeenAt: identity.LastSeenAt.Unix(),
		ObservationCount:        identity.ObservationCount,
		RegisteredApplicationID: identity.RegisteredApplicationID, RegisteredApplicationName: app.Name,
		RegisteredResourceID: identity.RegisteredResourceID, RegisteredResourceName: topologyResourceName(resource),
		RegisteredBy: identity.RegisteredBy, IgnoredBy: identity.IgnoredBy, IgnoreReason: identity.IgnoreReason,
		LastVerification: identity.LastVerification,
		ClientSubnets:    collectServiceIdentityClientSubnets(identity.EvidenceRefs),
		CreatedAt:        identity.CreatedAt.Unix(), UpdatedAt: identity.UpdatedAt.Unix(),
	}
	if identity.RegisteredAt != nil {
		dto.RegisteredAt = identity.RegisteredAt.Unix()
	}
	if identity.IgnoredAt != nil {
		dto.IgnoredAt = identity.IgnoredAt.Unix()
	}
	return dto
}

func (s *ServiceIdentityCandidateService) recordIdentityAudit(ctx context.Context, identityID, userID string, action AuditAction, payload map[string]any) {
	if s == nil || s.audit == nil {
		return
	}
	_ = s.audit.Record(ctx, AuditRecord{
		ResourceType: "service_identity_candidate", ResourceID: identityID,
		Action: action, UserID: userID, Payload: payload,
	})
}

// collectServiceIdentityClientSubnets 聚合证据引用中的脱敏客户端网段（去重、保序、上限 10）。
func collectServiceIdentityClientSubnets(refs []domain.ServiceIdentityEvidenceRef) []string {
	seen := map[string]bool{}
	out := make([]string, 0, 4)
	for _, ref := range refs {
		for _, subnet := range ref.ClientSubnets {
			subnet = strings.TrimSpace(subnet)
			if subnet == "" || seen[subnet] {
				continue
			}
			seen[subnet] = true
			out = append(out, subnet)
			if len(out) >= 10 {
				return out
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
