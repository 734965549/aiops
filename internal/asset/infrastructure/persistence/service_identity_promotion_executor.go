package persistence

import (
	"context"
	"errors"
	"strings"
	"time"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	"github.com/734965549/aiops/internal/asset/domain"
	"gorm.io/gorm"
)

// ServiceIdentityPromotionExecutor 在单事务内完成验证提升：
// 别名从未验证层迁入已验证层、资源标记已验证、候选写入验证快照。
type ServiceIdentityPromotionExecutor struct {
	db *gorm.DB
}

func NewServiceIdentityPromotionExecutor(db *gorm.DB) *ServiceIdentityPromotionExecutor {
	return &ServiceIdentityPromotionExecutor{db: db}
}

func (e *ServiceIdentityPromotionExecutor) PromoteVerificationAtomic(ctx context.Context, input assetapp.ServiceIdentityPromotionAtomicInput) (*assetapp.ServiceIdentityPromotionAtomicResult, error) {
	if e == nil || e.db == nil {
		return nil, errors.New("service identity promotion executor is not configured")
	}
	identityID := strings.TrimSpace(input.IdentityID)
	if identityID == "" {
		return nil, domain.ErrNotFound
	}
	if input.VerifiedAt.IsZero() {
		input.VerifiedAt = time.Now().UTC()
	}
	var out assetapp.ServiceIdentityPromotionAtomicResult
	err := e.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		appRepo := NewApplicationRepository(tx)
		resourceRepo := NewResourceRepository(tx)
		identityRepo := NewServiceIdentityCandidateRepository(tx)

		identityModel, err := lockServiceIdentityCandidate(tx, identityID)
		if err != nil {
			return err
		}
		identity := toServiceIdentityCandidateDomain(identityModel)
		if identity.Status != domain.ServiceIdentityStatusRegistered {
			return domain.ErrNotFound
		}
		app, resource, err := loadServiceIdentityArtifactsTx(ctx, appRepo, resourceRepo, &identity)
		if err != nil {
			return err
		}
		if resource.Verified {
			// 已验证：只刷新候选快照，不重复改写资产。
			identity.LastVerification = input.Verification
			if err := identityRepo.Update(ctx, &identity); err != nil {
				return err
			}
			out = assetapp.ServiceIdentityPromotionAtomicResult{
				Identity: identity, Application: *app, Resource: *resource, AlreadyVerified: true,
			}
			return nil
		}

		changed, err := mergeServiceIdentityAliasLayersTx(app, identity.IdentityName, true)
		if err != nil {
			return err
		}
		if changed {
			if err := appRepo.Update(ctx, app); err != nil {
				return err
			}
		}
		verifiedAt := input.VerifiedAt
		if err := resourceRepo.UpdateVerification(ctx, resource.ID, true, input.VerificationSource, &verifiedAt); err != nil {
			return err
		}
		resource.Verified = true
		resource.VerificationSource = strings.TrimSpace(input.VerificationSource)
		resource.VerifiedAt = &verifiedAt

		identity.LastVerification = input.Verification
		if err := identityRepo.Update(ctx, &identity); err != nil {
			return err
		}
		out = assetapp.ServiceIdentityPromotionAtomicResult{
			Identity: identity, Application: *app, Resource: *resource,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

var _ assetapp.ServiceIdentityPromotionExecutor = (*ServiceIdentityPromotionExecutor)(nil)
