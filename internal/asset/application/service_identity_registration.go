package application

import (
	"context"
	"strings"

	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// RegisterCandidate 将服务身份人工登记为业务应用下的源资源，并在事务后回放已存证据生成依赖候选。
func (s *ServiceIdentityCandidateService) RegisterCandidate(ctx context.Context, id string, actor Actor, in RegisterServiceIdentityInput) (*RegisterServiceIdentityResult, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if s.registrationExecutor == nil {
		return nil, apperr.New(apperr.CodeUnavailable, "service identity registration is not enabled")
	}
	identity, err := s.loadIdentity(ctx, id)
	if err != nil {
		return nil, err
	}

	var app domain.Application
	var resource domain.Resource
	alreadyRegistered := identity.Status == domain.ServiceIdentityStatusRegistered
	if !alreadyRegistered {
		if identity.Status != domain.ServiceIdentityStatusProposed && identity.Status != domain.ServiceIdentityStatusIgnored {
			return nil, apperr.New(apperr.CodeFailedPrecondition, "service identity status cannot be registered")
		}
		normalized, err := s.validateRegistrationInput(ctx, identity, in)
		if err != nil {
			return nil, err
		}
		verification := s.resolveRegistrationVerification(ctx, identity, in.PreVerifiedEvidence)
		out, err := s.registrationExecutor.RegisterAtomic(ctx, ServiceIdentityRegistrationAtomicInput{
			IdentityID: identity.ID, IdentityName: identity.IdentityName,
			ApplicationID: normalized.ApplicationID, ApplicationName: normalized.ApplicationName,
			NewApplicationID: s.newID(), ResourceID: s.newID(),
			ResourceName: normalized.ResourceName, ResourceType: normalized.ResourceType, AutoCreated: normalized.AutoCreated,
			RegisteredBy: strings.TrimSpace(actor.UserID), RegisteredAt: s.now().UTC(),
			Verified: verification.Matched, VerificationSource: verificationRegistrationSource(verification),
			Verification: verificationSnapshotFromEvidence(verification, s.now().UTC()),
		})
		if err != nil {
			return nil, wrapServiceIdentityError(err, "register service identity failed")
		}
		identity = &out.Identity
		app = out.Application
		resource = out.Resource
		alreadyRegistered = out.AlreadyRegistered
	} else {
		loadedApp, loadedResource, err := s.loadRegisteredArtifacts(ctx, identity)
		if err != nil {
			return nil, err
		}
		app = *loadedApp
		resource = *loadedResource
	}

	if !alreadyRegistered {
		s.recordIdentityAudit(ctx, identity.ID, actor.UserID, AuditRegisterServiceIdentity, map[string]any{
			"identity_name": identity.IdentityName, "application_id": app.ID, "application_name": app.Name,
			"resource_id": resource.ID, "resource_name": resource.Name, "result": "success",
		})
	}
	playback := DependencyPlaybackResult{}
	if s.dependencyGenerator != nil {
		playback = s.dependencyGenerator.GeneratePostgresCandidatesForIdentity(ctx, identity.IdentityName, resource, identity.EvidenceRefs)
	}
	identityDTO := serviceIdentityDTOFromArtifacts(identity, app, resource)
	appDTO := toApplicationDTO(app)
	resourceDTO := toResourceDTO(resource)
	result := &RegisterServiceIdentityResult{
		Identity: &identityDTO, Application: &appDTO, Resource: &resourceDTO,
		CandidatesCreated: playback.Created, CandidatesSkipped: playback.Skipped, CandidateIDs: playback.CandidateIDs,
		Verified: resource.Verified, VerificationSource: resource.VerificationSource,
	}
	if !result.Verified {
		result.TrustWarning = "identity_unverified"
	}
	return result, nil
}

// resolveRegistrationVerification 决定登记时的信任级别：
// 自动化链路传入的 PreVerified 结果直接使用；否则调用组合验证器实时查询独立证据。
// 验证器未装配或查询失败时按未验证处理——降级登记允许，但不写已验证别名层。
func (s *ServiceIdentityCandidateService) resolveRegistrationVerification(ctx context.Context, identity *domain.ServiceIdentityCandidate, preVerified *ServiceIdentityIndependentEvidence) *ServiceIdentityIndependentEvidence {
	if preVerified != nil {
		out := *preVerified
		if out.ServiceName == "" {
			out.ServiceName = identity.IdentityName
		}
		return &out
	}
	if s.verifier == nil {
		return &ServiceIdentityIndependentEvidence{Source: "composite", ServiceName: identity.IdentityName, Warning: "verifier_not_configured"}
	}
	evidence, err := s.verifier.VerifyServiceName(ctx, identity.IdentityName)
	if err != nil || evidence == nil {
		return &ServiceIdentityIndependentEvidence{Source: "composite", ServiceName: identity.IdentityName, Warning: "verification_error"}
	}
	return evidence
}

func verificationRegistrationSource(evidence *ServiceIdentityIndependentEvidence) string {
	if evidence == nil || !evidence.Matched {
		return ""
	}
	if evidence.Source == "composite" && len(evidence.AllSources) > 0 {
		return evidence.AllSources[0]
	}
	return evidence.Source
}

func (s *ServiceIdentityCandidateService) validateRegistrationInput(ctx context.Context, identity *domain.ServiceIdentityCandidate, in RegisterServiceIdentityInput) (RegisterServiceIdentityInput, error) {
	out := RegisterServiceIdentityInput{
		ApplicationID:   strings.TrimSpace(in.ApplicationID),
		ApplicationName: strings.TrimSpace(in.ApplicationName),
		ResourceName:    strings.TrimSpace(in.ResourceName),
		ResourceType:    strings.ToLower(strings.TrimSpace(in.ResourceType)),
	}
	if (out.ApplicationID == "") == (out.ApplicationName == "") {
		return out, apperr.New(apperr.CodeInvalidArgument, "exactly one of application_id or application_name is required")
	}
	if len([]rune(out.ApplicationName)) > 128 {
		return out, apperr.New(apperr.CodeInvalidArgument, "application_name must be at most 128 characters")
	}
	if out.ResourceName == "" {
		out.ResourceName = identity.IdentityName
	}
	if out.ResourceName == "" || len([]rune(out.ResourceName)) > 255 {
		return out, apperr.New(apperr.CodeInvalidArgument, "resource_name is required and must be at most 255 characters")
	}
	if out.ResourceType == "" {
		out.ResourceType = "service"
	}
	if len([]rune(out.ResourceType)) > 64 || isServiceIdentityInvalidResourceType(out.ResourceType) {
		return out, apperr.New(apperr.CodeInvalidArgument, "resource_type cannot be a downstream infrastructure type")
	}
	if !domain.ValidObservabilityServiceName(identity.IdentityName) {
		return out, apperr.New(apperr.CodeInvalidArgument, "identity_name cannot be stored as an observability service name")
	}
	if out.ApplicationID == "" {
		return out, nil
	}
	app, err := s.apps.GetByID(ctx, out.ApplicationID)
	if err != nil {
		return out, wrapAssetError(err, "load registration application failed")
	}
	if strings.HasPrefix(app.ID, "cloud-") {
		return out, apperr.New(apperr.CodeInvalidArgument, "cloud container application cannot register a service identity")
	}
	if _, err := mergeServiceIdentityAlias(app.ObservabilityServiceNames, identity.IdentityName); err != nil {
		return out, err
	}
	return out, nil
}

func mergeServiceIdentityAlias(existing []string, identityName string) ([]string, error) {
	normalized := domain.NormalizeObservabilityServiceNames(existing)
	for _, value := range normalized {
		if value == identityName {
			return normalized, nil
		}
	}
	if len(normalized) >= 20 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "observability_service_names supports at most 20 entries")
	}
	return append(normalized, identityName), nil
}

func isServiceIdentityInvalidResourceType(resourceType string) bool {
	switch strings.ToLower(strings.TrimSpace(resourceType)) {
	case "database", "cache", "middleware", "storage", "network":
		return true
	default:
		return false
	}
}

func (s *ServiceIdentityCandidateService) loadRegisteredArtifacts(ctx context.Context, identity *domain.ServiceIdentityCandidate) (*domain.Application, *domain.Resource, error) {
	app, err := s.apps.GetByID(ctx, identity.RegisteredApplicationID)
	if err != nil {
		return nil, nil, wrapAssetError(err, "load registered application failed")
	}
	resource, err := s.resources.GetByID(ctx, identity.RegisteredResourceID)
	if err != nil {
		return nil, nil, wrapAssetError(err, "load registered resource failed")
	}
	return app, resource, nil
}

func wrapServiceIdentityError(err error, op string) error {
	if err == nil {
		return nil
	}
	if apperr.CodeOf(err) != apperr.CodeInternal {
		return err
	}
	return wrapAssetError(err, op)
}
