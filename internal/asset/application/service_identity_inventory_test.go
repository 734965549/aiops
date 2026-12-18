package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

// 批次 L11b 回归测试（203 实测缺陷）：提升判定曾排在 resolvable 短路之后——
// 已登记未验证身份的别名在 unverified_service_names、资源与身份同名，
// resolvable 一律视为「已解析」跳过，promoted 恒为 0。

type fakeInventoryScanner struct {
	items []ServiceInventoryItem
}

func (f *fakeInventoryScanner) ScanServiceNames(context.Context) ([]ServiceInventoryItem, error) {
	return f.items, nil
}

// fakePromotionExecutor 模拟真实原子提升：别名从未验证层迁入验证层、资源置 verified、候选快照更新。
type fakePromotionExecutor struct {
	apps       *fakeAppRepo
	resources  *fakeResRepo
	identities *fakeServiceIdentityRepo
}

func (e *fakePromotionExecutor) PromoteVerificationAtomic(_ context.Context, input ServiceIdentityPromotionAtomicInput) (*ServiceIdentityPromotionAtomicResult, error) {
	identity, err := e.identities.GetByID(context.Background(), input.IdentityID)
	if err != nil {
		return nil, err
	}
	app, err := e.apps.GetByID(context.Background(), identity.RegisteredApplicationID)
	if err != nil {
		return nil, err
	}
	resource, err := e.resources.GetByID(context.Background(), identity.RegisteredResourceID)
	if err != nil {
		return nil, err
	}
	if resource.Verified {
		return &ServiceIdentityPromotionAtomicResult{Identity: *identity, Application: *app, Resource: *resource, AlreadyVerified: true}, nil
	}
	resource.Verified = true
	resource.VerificationSource = input.VerificationSource
	if err := e.resources.Update(context.Background(), resource); err != nil {
		return nil, err
	}
	unverified := make([]string, 0, len(app.UnverifiedServiceNames))
	for _, alias := range app.UnverifiedServiceNames {
		if alias != identity.IdentityName {
			unverified = append(unverified, alias)
		}
	}
	app.UnverifiedServiceNames = unverified
	merged, err := mergeServiceIdentityAlias(app.ObservabilityServiceNames, identity.IdentityName)
	if err != nil {
		return nil, err
	}
	app.ObservabilityServiceNames = merged
	if err := e.apps.Update(context.Background(), app); err != nil {
		return nil, err
	}
	identity.LastVerification = input.Verification
	if err := e.identities.Update(context.Background(), identity); err != nil {
		return nil, err
	}
	return &ServiceIdentityPromotionAtomicResult{Identity: *identity, Application: *app, Resource: *resource}, nil
}

func inventoryFixture() (*ServiceIdentityCandidateService, *fakeAppRepo, *fakeResRepo, *fakeServiceIdentityRepo) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{}}
	resources := &fakeResRepo{}
	identities := &fakeServiceIdentityRepo{}
	svc := NewServiceIdentityCandidateService(apps, resources, identities, nil, nil)
	svc.SetPromotionExecutor(&fakePromotionExecutor{apps: apps, resources: resources, identities: identities})
	return svc, apps, resources, identities
}

// registerUnverified 预置一个已登记未验证身份：候选 registered、别名在 unverified 层、同名资源 verified=false。
func registerUnverified(apps *fakeAppRepo, resources *fakeResRepo, identities *fakeServiceIdentityRepo, name string) {
	now := time.Now().UTC()
	app := domain.Application{ID: "app-1", Name: "fe-app", UnverifiedServiceNames: []string{name}, CreatedAt: now, UpdatedAt: now}
	_ = apps.Create(context.Background(), &app)
	res := domain.Resource{ID: "res-1", ApplicationID: "app-1", Name: name, ResourceType: "service", Verified: false, SyncStatus: domain.SyncStatusActive, CreatedAt: now, UpdatedAt: now}
	_ = resources.Create(context.Background(), &res)
	_ = identities.Create(context.Background(), &domain.ServiceIdentityCandidate{
		ID: "id-1", IdentityName: name, Status: domain.ServiceIdentityStatusRegistered,
		RegisteredApplicationID: "app-1", RegisteredResourceID: "res-1",
	})
}

func TestDiscoverInventoryPromotesRegisteredUnverifiedIdentity(t *testing.T) {
	svc, apps, resources, identities := inventoryFixture()
	registerUnverified(apps, resources, identities, "xk-order2")
	svc.SetInventoryScanner(&fakeInventoryScanner{items: []ServiceInventoryItem{{Name: "xk-order2", AccountID: "acc-1", EntryCount: 9}}})

	result, err := svc.DiscoverServiceInventory(context.Background(), Actor{UserID: "u1"})
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if result.Promoted != 1 {
		t.Fatalf("registered unverified identity hit by inventory must promote, got %+v", result)
	}
	if result.AlreadyResolved != 0 || result.CandidatesCreated != 0 || result.CandidatesUpdated != 0 {
		t.Fatalf("promotion must short-circuit before resolvable/upsert: %+v", result)
	}
	res, _ := resources.GetByID(context.Background(), "res-1")
	if !res.Verified || res.VerificationSource != "signoz_service_inventory" {
		t.Fatalf("resource must be verified with inventory source: %+v", res)
	}
	app, _ := apps.GetByID(context.Background(), "app-1")
	if len(app.UnverifiedServiceNames) != 0 || len(app.ObservabilityServiceNames) != 1 {
		t.Fatalf("alias must move from unverified to verified layer: %+v", app)
	}
}

func TestDiscoverInventoryVerifiedIdentityCountsAlreadyResolved(t *testing.T) {
	svc, apps, resources, identities := inventoryFixture()
	registerUnverified(apps, resources, identities, "xk-order2")
	// 预置为已验证：资源 verified、别名在验证层
	res, _ := resources.GetByID(context.Background(), "res-1")
	res.Verified = true
	_ = resources.Update(context.Background(), res)
	app, _ := apps.GetByID(context.Background(), "app-1")
	app.UnverifiedServiceNames = nil
	app.ObservabilityServiceNames = []string{"xk-order2"}
	_ = apps.Update(context.Background(), app)

	svc.SetInventoryScanner(&fakeInventoryScanner{items: []ServiceInventoryItem{{Name: "xk-order2", AccountID: "acc-1", EntryCount: 9}}})
	result, err := svc.DiscoverServiceInventory(context.Background(), Actor{UserID: "u1"})
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if result.AlreadyResolved != 1 || result.Promoted != 0 {
		t.Fatalf("verified identity must count already_resolved without re-promotion: %+v", result)
	}
}

func TestDiscoverInventoryCreatesCandidateForUnknownName(t *testing.T) {
	svc, _, _, _ := inventoryFixture()
	svc.SetInventoryScanner(&fakeInventoryScanner{items: []ServiceInventoryItem{{Name: "new-svc", AccountID: "acc-1", EntryCount: 3}}})
	result, err := svc.DiscoverServiceInventory(context.Background(), Actor{UserID: "u1"})
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if result.CandidatesCreated != 1 || result.Promoted != 0 || result.AlreadyResolved != 0 {
		t.Fatalf("unknown name must create candidate: %+v", result)
	}
}

func TestDiscoverInventoryUpdatesProposedCandidateWithoutPromotion(t *testing.T) {
	svc, _, _, identities := inventoryFixture()
	_ = identities.Create(context.Background(), &domain.ServiceIdentityCandidate{
		ID: "id-9", IdentityName: "quiet-svc", Status: domain.ServiceIdentityStatusProposed,
	})
	svc.SetInventoryScanner(&fakeInventoryScanner{items: []ServiceInventoryItem{{Name: "quiet-svc", AccountID: "acc-1", EntryCount: 2}}})
	result, err := svc.DiscoverServiceInventory(context.Background(), Actor{UserID: "u1"})
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if result.CandidatesUpdated != 1 || result.Promoted != 0 {
		t.Fatalf("proposed candidate must be observation-updated, not promoted: %+v", result)
	}
}
