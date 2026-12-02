package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	"github.com/734965549/aiops/internal/asset/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ServiceIdentityRegistrationExecutor 用数据库事务保证“应用/别名/资源/身份状态”要么全部登记成功，要么全部回滚。
type ServiceIdentityRegistrationExecutor struct {
	db *gorm.DB
}

func NewServiceIdentityRegistrationExecutor(db *gorm.DB) *ServiceIdentityRegistrationExecutor {
	return &ServiceIdentityRegistrationExecutor{db: db}
}

func (e *ServiceIdentityRegistrationExecutor) RegisterAtomic(ctx context.Context, input assetapp.ServiceIdentityRegistrationAtomicInput) (*assetapp.ServiceIdentityRegistrationAtomicResult, error) {
	if e == nil || e.db == nil {
		return nil, errors.New("service identity registration executor is not configured")
	}
	input = normalizeServiceIdentityRegistrationInput(input)
	if err := validateServiceIdentityRegistrationInput(input); err != nil {
		return nil, err
	}
	var out assetapp.ServiceIdentityRegistrationAtomicResult
	err := e.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		identityRepo := NewServiceIdentityCandidateRepository(tx)
		appRepo := NewApplicationRepository(tx)
		resourceRepo := NewResourceRepository(tx)

		identityModel, err := lockServiceIdentityCandidate(tx, input.IdentityID)
		if err != nil {
			return err
		}
		identity := toServiceIdentityCandidateDomain(identityModel)
		if identity.Status == domain.ServiceIdentityStatusRegistered {
			app, resource, err := loadServiceIdentityArtifactsTx(ctx, appRepo, resourceRepo, &identity)
			if err != nil {
				return err
			}
			out = assetapp.ServiceIdentityRegistrationAtomicResult{
				Identity: identity, Application: *app, Resource: *resource, AlreadyRegistered: true,
			}
			return nil
		}
		if identity.Status != domain.ServiceIdentityStatusProposed && identity.Status != domain.ServiceIdentityStatusIgnored {
			return apperr.New(apperr.CodeFailedPrecondition, "service identity status cannot be registered")
		}

		var app domain.Application
		if input.ApplicationID != "" {
			appModel, err := lockApplicationForRegistration(tx, input.ApplicationID)
			if err != nil {
				return err
			}
			app = toApplicationDomain(appModel)
			if strings.HasPrefix(app.ID, "cloud-") {
				return apperr.New(apperr.CodeInvalidArgument, "cloud container application cannot register a service identity")
			}
			changed, err := mergeServiceIdentityAliasLayersTx(&app, input.IdentityName, input.Verified)
			if err != nil {
				return err
			}
			if changed {
				if err := appRepo.Update(ctx, &app); err != nil {
					return err
				}
			}
		} else {
			app = domain.Application{
				ID: input.NewApplicationID, Name: input.ApplicationName,
				Origin: domain.ApplicationOriginIdentityRegistration,
			}
			if input.Verified {
				app.ObservabilityServiceNames = []string{input.IdentityName}
			} else {
				app.UnverifiedServiceNames = []string{input.IdentityName}
			}
			if err := appRepo.Create(ctx, &app); err != nil {
				return err
			}
		}

		resource := domain.Resource{
			ID: input.ResourceID, ApplicationID: app.ID, Name: input.ResourceName,
			ResourceType: input.ResourceType, Source: domain.ResourceSourceIdentityRegistration,
			Verified: input.Verified, VerificationSource: strings.TrimSpace(input.VerificationSource),
		}
		if input.Verified {
			verifiedAt := input.RegisteredAt
			resource.VerifiedAt = &verifiedAt
		}
		if err := resourceRepo.Create(ctx, &resource); err != nil {
			return err
		}

		identity.Status = domain.ServiceIdentityStatusRegistered
		identity.RegisteredApplicationID = app.ID
		identity.RegisteredResourceID = resource.ID
		identity.RegisteredBy = input.RegisteredBy
		identity.RegisteredAt = &input.RegisteredAt
		identity.IgnoredBy = ""
		identity.IgnoredAt = nil
		identity.IgnoreReason = ""
		identity.LastVerification = input.Verification
		if err := identityRepo.Update(ctx, &identity); err != nil {
			return err
		}
		out = assetapp.ServiceIdentityRegistrationAtomicResult{
			Identity: identity, Application: app, Resource: resource,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func normalizeServiceIdentityRegistrationInput(input assetapp.ServiceIdentityRegistrationAtomicInput) assetapp.ServiceIdentityRegistrationAtomicInput {
	input.IdentityID = strings.TrimSpace(input.IdentityID)
	input.IdentityName = strings.TrimSpace(input.IdentityName)
	input.ApplicationID = strings.TrimSpace(input.ApplicationID)
	input.ApplicationName = strings.TrimSpace(input.ApplicationName)
	input.NewApplicationID = strings.TrimSpace(input.NewApplicationID)
	input.ResourceID = strings.TrimSpace(input.ResourceID)
	input.ResourceName = strings.TrimSpace(input.ResourceName)
	input.ResourceType = strings.ToLower(strings.TrimSpace(input.ResourceType))
	input.RegisteredBy = strings.TrimSpace(input.RegisteredBy)
	if input.NewApplicationID == "" {
		input.NewApplicationID = uuid.NewString()
	}
	if input.ResourceID == "" {
		input.ResourceID = uuid.NewString()
	}
	if input.ResourceType == "" {
		input.ResourceType = "service"
	}
	if input.RegisteredAt.IsZero() {
		input.RegisteredAt = time.Now().UTC()
	}
	return input
}

func validateServiceIdentityRegistrationInput(input assetapp.ServiceIdentityRegistrationAtomicInput) error {
	if input.IdentityID == "" || input.IdentityName == "" {
		return apperr.New(apperr.CodeInvalidArgument, "identity_id and identity_name are required")
	}
	if (input.ApplicationID == "") == (input.ApplicationName == "") {
		return apperr.New(apperr.CodeInvalidArgument, "exactly one of application_id or application_name is required")
	}
	if input.ResourceName == "" || len([]rune(input.ResourceName)) > 255 {
		return apperr.New(apperr.CodeInvalidArgument, "resource_name is required and must be at most 255 characters")
	}
	switch input.ResourceType {
	case "database", "cache", "middleware", "storage", "network":
		return apperr.New(apperr.CodeInvalidArgument, "resource_type cannot be a downstream infrastructure type")
	}
	if !domain.ValidObservabilityServiceName(input.IdentityName) {
		return apperr.New(apperr.CodeInvalidArgument, "identity_name cannot be stored as an observability service name")
	}
	return nil
}

func lockServiceIdentityCandidate(tx *gorm.DB, identityID string) (*serviceIdentityCandidateModel, error) {
	var row serviceIdentityCandidateModel
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("identity_id = ?", identityID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func lockApplicationForRegistration(tx *gorm.DB, applicationID string) (*applicationModel, error) {
	var row applicationModel
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("application_id = ?", applicationID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func loadServiceIdentityArtifactsTx(ctx context.Context, appRepo *ApplicationRepository, resourceRepo *ResourceRepository, identity *domain.ServiceIdentityCandidate) (*domain.Application, *domain.Resource, error) {
	app, err := appRepo.GetByID(ctx, identity.RegisteredApplicationID)
	if err != nil {
		return nil, nil, err
	}
	resource, err := resourceRepo.GetByID(ctx, identity.RegisteredResourceID)
	if err != nil {
		return nil, nil, err
	}
	return app, resource, nil
}

// mergeServiceIdentityAliasLayersTx 把 identity_name 合并进目标别名层（已验证/未验证），
// 同时从另一层移除，保证同一别名只存在于一个层。返回应用是否发生变化。
func mergeServiceIdentityAliasLayersTx(app *domain.Application, identityName string, verified bool) (bool, error) {
	beforeVerified := append([]string(nil), app.ObservabilityServiceNames...)
	beforeUnverified := append([]string(nil), app.UnverifiedServiceNames...)
	app.ObservabilityServiceNames = removeServiceIdentityAlias(app.ObservabilityServiceNames, identityName)
	app.UnverifiedServiceNames = removeServiceIdentityAlias(app.UnverifiedServiceNames, identityName)
	if verified {
		merged, err := mergeServiceIdentityAliasInto(app.ObservabilityServiceNames, identityName, "observability_service_names")
		if err != nil {
			return false, err
		}
		app.ObservabilityServiceNames = merged
	} else {
		merged, err := mergeServiceIdentityAliasInto(app.UnverifiedServiceNames, identityName, "unverified_service_names")
		if err != nil {
			return false, err
		}
		app.UnverifiedServiceNames = merged
	}
	return !sameStringSlice(beforeVerified, app.ObservabilityServiceNames) || !sameStringSlice(beforeUnverified, app.UnverifiedServiceNames), nil
}

func removeServiceIdentityAlias(existing []string, identityName string) []string {
	normalized := domain.NormalizeObservabilityServiceNames(existing)
	out := make([]string, 0, len(normalized))
	for _, value := range normalized {
		if value == identityName {
			continue
		}
		out = append(out, value)
	}
	return out
}

func mergeServiceIdentityAliasInto(existing []string, identityName, field string) ([]string, error) {
	normalized := domain.NormalizeObservabilityServiceNames(existing)
	for _, value := range normalized {
		if value == identityName {
			return normalized, nil
		}
	}
	if len(normalized) >= 20 {
		return nil, apperr.Newf(apperr.CodeInvalidArgument, "%s supports at most 20 entries", field)
	}
	return append(normalized, identityName), nil
}

func sameStringSlice(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
