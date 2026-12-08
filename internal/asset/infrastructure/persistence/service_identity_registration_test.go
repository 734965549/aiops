package persistence

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/google/uuid"
)

func TestServiceIdentityCandidateRepositoryJSONBRoundTripAndUnique(t *testing.T) {
	db := openAssetTestPostgres(t)
	repo := NewServiceIdentityCandidateRepository(db)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	suffix := uuid.NewString()[:8]
	identityName := "it-identity-" + suffix
	candidate := &domain.ServiceIdentityCandidate{
		ID: uuid.NewString(), IdentityName: identityName, Status: domain.ServiceIdentityStatusProposed,
		EvidenceRefs: []domain.ServiceIdentityEvidenceRef{{
			EvidenceID: "ev-" + suffix, EvidenceType: "postgres_activity", ObservedAt: now.Unix(),
			TargetResourceID: "res-rds", TargetResourceName: "postgres", DatabaseNames: []string{"orders", "billing"}, SessionCount: 3,
		}},
		FirstSeenAt: now, LastSeenAt: now, ObservationCount: 1,
	}
	if err := repo.Create(ctx, candidate); err != nil {
		t.Fatalf("create identity: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Exec("DELETE FROM asset_service_identity_candidate WHERE identity_name = ?", identityName).Error; err != nil {
			t.Errorf("cleanup identity: %v", err)
		}
	})
	loaded, err := repo.GetByName(ctx, identityName)
	if err != nil {
		t.Fatalf("load identity: %v", err)
	}
	if loaded.EvidenceRefs[0].TargetResourceName != "postgres" || len(loaded.EvidenceRefs[0].DatabaseNames) != 2 || loaded.ObservationCount != 1 {
		t.Fatalf("jsonb round trip mismatch: %+v", loaded)
	}
	duplicate := &domain.ServiceIdentityCandidate{ID: uuid.NewString(), IdentityName: identityName, Status: domain.ServiceIdentityStatusProposed, FirstSeenAt: now, LastSeenAt: now}
	if err := repo.Create(ctx, duplicate); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("duplicate identity_name must map to ErrAlreadyExists, got %v", err)
	}

	loaded.IgnoredBy = "u-1"
	loaded.IgnoreReason = "generic"
	ignoredAt := now.Add(time.Minute)
	loaded.IgnoredAt = &ignoredAt
	loaded.Status = domain.ServiceIdentityStatusIgnored
	if err := repo.Update(ctx, loaded); err != nil {
		t.Fatalf("optimistic update: %v", err)
	}
	firstUpdatedAt := loaded.UpdatedAt
	if firstUpdatedAt.IsZero() {
		t.Fatal("update must refresh updated_at")
	}
	if err := repo.Update(ctx, loaded); err != nil {
		t.Fatalf("second update with refreshed timestamp: %v", err)
	}
	if !loaded.UpdatedAt.After(firstUpdatedAt) && !loaded.UpdatedAt.Equal(firstUpdatedAt) {
		t.Fatalf("updated_at regression: first=%v second=%v", firstUpdatedAt, loaded.UpdatedAt)
	}
}

func TestServiceIdentityRegistrationExecutorAtomicAndConcurrentIdempotent(t *testing.T) {
	db := openAssetTestPostgres(t)
	ctx := context.Background()
	identityRepo := NewServiceIdentityCandidateRepository(db)
	executor := NewServiceIdentityRegistrationExecutor(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	suffix := uuid.NewString()[:8]
	identityName := "it-register-" + suffix
	identity := &domain.ServiceIdentityCandidate{
		ID: uuid.NewString(), IdentityName: identityName, Status: domain.ServiceIdentityStatusProposed,
		FirstSeenAt: now, LastSeenAt: now, ObservationCount: 1,
	}
	if err := identityRepo.Create(ctx, identity); err != nil {
		t.Fatalf("create identity: %v", err)
	}
	appName := "it-app-" + suffix
	input := assetapp.ServiceIdentityRegistrationAtomicInput{
		IdentityID: identity.ID, IdentityName: identity.IdentityName,
		ApplicationName: appName, NewApplicationID: uuid.NewString(), ResourceID: uuid.NewString(),
		ResourceName: identityName, ResourceType: "service", RegisteredBy: "u-test", RegisteredAt: now,
	}
	cleanup := func() {
		_ = db.Exec("DELETE FROM asset_service_identity_candidate WHERE identity_id = ?", identity.ID).Error
		_ = db.Exec("DELETE FROM asset_resource WHERE application_id IN (SELECT application_id FROM asset_application WHERE name = ?)", appName).Error
		_ = db.Exec("DELETE FROM asset_application WHERE name = ?", appName).Error
	}
	t.Cleanup(cleanup)

	const workers = 2
	results := make([]*assetapp.ServiceIdentityRegistrationAtomicResult, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			results[index], errs[index] = executor.RegisterAtomic(ctx, input)
		}(i)
	}
	wg.Wait()
	for i := range errs {
		if errs[i] != nil {
			t.Fatalf("concurrent register %d: %v", i, errs[i])
		}
	}
	if results[0].Application.ID != results[1].Application.ID || results[0].Resource.ID != results[1].Resource.ID {
		t.Fatalf("concurrent registrations must return same artifacts: %+v / %+v", results[0], results[1])
	}
	already := 0
	for _, result := range results {
		if result.AlreadyRegistered {
			already++
		}
	}
	if already != 1 {
		t.Fatalf("exactly one concurrent registration should observe registered state, got %d", already)
	}
	loaded, err := identityRepo.GetByID(ctx, identity.ID)
	if err != nil {
		t.Fatalf("reload identity: %v", err)
	}
	if loaded.Status != domain.ServiceIdentityStatusRegistered || loaded.RegisteredApplicationID == "" || loaded.RegisteredResourceID == "" {
		t.Fatalf("identity not registered: %+v", loaded)
	}
	var appCount, resourceCount int64
	if err := db.Table("asset_application").Where("name = ?", appName).Count(&appCount).Error; err != nil {
		t.Fatalf("count apps: %v", err)
	}
	if err := db.Table("asset_resource").Where("application_id = ?", loaded.RegisteredApplicationID).Count(&resourceCount).Error; err != nil {
		t.Fatalf("count resources: %v", err)
	}
	if appCount != 1 || resourceCount != 1 {
		t.Fatalf("transaction artifacts duplicated: apps=%d resources=%d", appCount, resourceCount)
	}
}

func TestServiceIdentityRegistrationExecutorExistingApplicationMergesAlias(t *testing.T) {
	db := openAssetTestPostgres(t)
	ctx := context.Background()
	appRepo := NewApplicationRepository(db)
	identityRepo := NewServiceIdentityCandidateRepository(db)
	executor := NewServiceIdentityRegistrationExecutor(db)
	suffix := uuid.NewString()[:8]
	appID := uuid.NewString()
	appName := "it-existing-" + suffix
	identityName := "it-alias-" + suffix
	app := &domain.Application{ID: appID, Name: appName, ObservabilityServiceNames: []string{"existing"}}
	if err := appRepo.Create(ctx, app); err != nil {
		t.Fatalf("create app: %v", err)
	}
	now := time.Now().UTC()
	identity := &domain.ServiceIdentityCandidate{ID: uuid.NewString(), IdentityName: identityName, Status: domain.ServiceIdentityStatusIgnored, FirstSeenAt: now, LastSeenAt: now, IgnoredBy: "u-old", IgnoreReason: strings.Repeat("x", 3)}
	if err := identityRepo.Create(ctx, identity); err != nil {
		t.Fatalf("create identity: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM asset_service_identity_candidate WHERE identity_id = ?", identity.ID).Error
		_ = db.Exec("DELETE FROM asset_resource WHERE application_id = ?", appID).Error
		_ = db.Exec("DELETE FROM asset_application WHERE application_id = ?", appID).Error
	})
	result, err := executor.RegisterAtomic(ctx, assetapp.ServiceIdentityRegistrationAtomicInput{
		IdentityID: identity.ID, IdentityName: identityName, ApplicationID: appID,
		ResourceID: uuid.NewString(), ResourceName: identityName, ResourceType: "deployment",
		RegisteredBy: "u-test", RegisteredAt: now, Verified: true,
	})
	if err != nil {
		t.Fatalf("register existing app: %v", err)
	}
	if fmt.Sprint(result.Application.ObservabilityServiceNames) != fmt.Sprint([]string{"existing", identityName}) {
		t.Fatalf("alias not merged in order: %+v", result.Application.ObservabilityServiceNames)
	}
	loadedApp, err := appRepo.GetByID(ctx, appID)
	if err != nil {
		t.Fatalf("reload app: %v", err)
	}
	if len(loadedApp.ObservabilityServiceNames) != 2 || loadedApp.ObservabilityServiceNames[1] != identityName {
		t.Fatalf("alias merge not persisted: %+v", loadedApp.ObservabilityServiceNames)
	}
	loadedIdentity, err := identityRepo.GetByID(ctx, identity.ID)
	if err != nil {
		t.Fatalf("reload identity: %v", err)
	}
	if loadedIdentity.Status != domain.ServiceIdentityStatusRegistered || loadedIdentity.IgnoreReason != "" || loadedIdentity.IgnoredAt != nil {
		t.Fatalf("register must clear ignored metadata: %+v", loadedIdentity)
	}
}
