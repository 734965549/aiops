package application

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// scopeRuleAuthz 按 team/region 集合规则放行，模拟 enforceDataScope 的 OR 语义：
// team 命中时任意 region 检查都放行（team 范围不区分 region）；region 命中只放行该 region。
type scopeRuleAuthz struct {
	allowAll       bool
	allowedTeams   map[string]bool
	allowedRegions map[string]bool
	listTeams      []string
	listHasAll     bool
	listErr        error
}

func (f *scopeRuleAuthz) Authorize(_ context.Context, in AuthorizationInput) (*AuthorizationResult, error) {
	if f.allowAll {
		return &AuthorizationResult{Allowed: true}, nil
	}
	if f.allowedTeams[strings.TrimSpace(in.ObjectTeam)] {
		return &AuthorizationResult{Allowed: true}, nil
	}
	if region := strings.TrimSpace(in.ObjectRegion); region != "" && f.allowedRegions[region] {
		return &AuthorizationResult{Allowed: true}, nil
	}
	return &AuthorizationResult{Allowed: false}, nil
}

func (f *scopeRuleAuthz) ResolveAccessibleOwnerTeams(context.Context, string) ([]string, bool, error) {
	return f.listTeams, f.listHasAll, f.listErr
}

// newScopedSyncService 构造装配指定数据范围能力的同步服务。
func newScopedSyncService(authz *scopeRuleAuthz, accountScopes AccountScopePort, ownerTeam string, regions []string) (*SyncService, *fakeSyncBatchRepo) {
	apps := &fakeAppRepo{apps: map[string]domain.Application{}}
	resources := &fakeResRepo{}
	batches := &fakeSyncBatchRepo{}
	bindFakePromote(batches, resources)
	discovery := &fakeDiscoveryPort{
		resources: []obsdomain.CloudResource{
			{ResourceID: "res-scope-1", Name: "ecs-scope-1", Type: "ecs", Region: regions[0], Status: "running", ProviderRef: "ecs-scope-1"},
		},
	}
	accounts := &fakeIntegrationAccountPort{
		account: &SyncAccountSnapshot{
			AccountID: "acc-scope", Provider: "huawei_cloud", Regions: regions, Enabled: true, OwnerTeam: ownerTeam,
		},
	}
	svc := NewSyncService(apps, resources, batches, discovery, accounts, nil)
	if authz != nil {
		svc.SetDataScope(authz, accountScopes)
	}
	return svc, batches
}

func TestSyncService_TriggerSyncScopeTeamAllowed(t *testing.T) {
	authz := &scopeRuleAuthz{allowedTeams: map[string]bool{"sre": true}}
	svc, _ := newScopedSyncService(authz, &fakeAccountScope{}, "sre", []string{"cn-north-4"})
	if _, err := svc.TriggerSync(context.Background(), Actor{UserID: "u1"}, TriggerSyncInput{AccountID: "acc-scope"}); err != nil {
		t.Fatalf("expected team-scoped trigger allowed, got %v", err)
	}
	svc.Wait()
}

func TestSyncService_TriggerSyncScopeTeamDenied(t *testing.T) {
	authz := &scopeRuleAuthz{allowedTeams: map[string]bool{"dba": true}}
	svc, batches := newScopedSyncService(authz, &fakeAccountScope{}, "sre", []string{"cn-north-4"})
	_, err := svc.TriggerSync(context.Background(), Actor{UserID: "u1"}, TriggerSyncInput{AccountID: "acc-scope"})
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("expected permission denied, got %v", err)
	}
	if len(batches.rows) != 0 {
		t.Fatalf("expected no batch created when scope denied, got %d", len(batches.rows))
	}
	svc.Wait()
}

func TestSyncService_TriggerSyncScopeHasAll(t *testing.T) {
	authz := &scopeRuleAuthz{allowAll: true}
	svc, _ := newScopedSyncService(authz, &fakeAccountScope{}, "sre", []string{"cn-north-4"})
	if _, err := svc.TriggerSync(context.Background(), Actor{UserID: "u1"}, TriggerSyncInput{AccountID: "acc-scope"}); err != nil {
		t.Fatalf("expected all-scope trigger allowed, got %v", err)
	}
	svc.Wait()
}

func TestSyncService_TriggerSyncScopeMultiRegionFullHit(t *testing.T) {
	authz := &scopeRuleAuthz{allowedRegions: map[string]bool{"cn-north-4": true, "cn-east-3": true}}
	svc, _ := newScopedSyncService(authz, &fakeAccountScope{}, "sre", []string{"cn-north-4", "cn-east-3"})
	if _, err := svc.TriggerSync(context.Background(), Actor{UserID: "u1"}, TriggerSyncInput{AccountID: "acc-scope"}); err != nil {
		t.Fatalf("expected multi-region full-hit trigger allowed, got %v", err)
	}
	svc.Wait()
}

func TestSyncService_TriggerSyncScopeMultiRegionPartialHit(t *testing.T) {
	authz := &scopeRuleAuthz{allowedRegions: map[string]bool{"cn-north-4": true}}
	svc, batches := newScopedSyncService(authz, &fakeAccountScope{}, "sre", []string{"cn-north-4", "cn-east-3"})
	_, err := svc.TriggerSync(context.Background(), Actor{UserID: "u1"}, TriggerSyncInput{AccountID: "acc-scope"})
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("expected partial-hit trigger denied, got %v", err)
	}
	if len(batches.rows) != 0 {
		t.Fatalf("expected no batch created on partial hit, got %d", len(batches.rows))
	}
	svc.Wait()
}

func TestSyncService_TriggerSyncScopeTeamCoversAllRegions(t *testing.T) {
	// team 命中时任意 region 检查都放行（team 范围不区分 region），多 region 全部通过。
	authz := &scopeRuleAuthz{allowedTeams: map[string]bool{"sre": true}}
	svc, _ := newScopedSyncService(authz, &fakeAccountScope{}, "sre", []string{"cn-north-4", "cn-east-3", "cn-south-1"})
	if _, err := svc.TriggerSync(context.Background(), Actor{UserID: "u1"}, TriggerSyncInput{AccountID: "acc-scope"}); err != nil {
		t.Fatalf("expected team scope to cover all regions, got %v", err)
	}
	svc.Wait()
}

func TestSyncService_TriggerSyncScopeGuardMissing(t *testing.T) {
	svc, _ := newScopedSyncService(nil, nil, "sre", []string{"cn-north-4"})
	_, err := svc.TriggerSync(context.Background(), Actor{UserID: "u1"}, TriggerSyncInput{AccountID: "acc-scope"})
	if apperr.CodeOf(err) != apperr.CodeUnavailable {
		t.Fatalf("expected fail-closed unavailable, got %v", err)
	}
	svc.Wait()
}

func TestSyncService_GetBatchScopeAllowed(t *testing.T) {
	authz := &scopeRuleAuthz{allowedTeams: map[string]bool{"sre": true}}
	svc, batches := newScopedSyncService(authz, &fakeAccountScope{ownerTeam: "sre", regions: []string{"cn-north-4"}}, "sre", []string{"cn-north-4"})
	batches.rows = append(batches.rows, domain.SyncBatch{
		BatchID: "sync-b1", IntegrationAccountID: "acc-scope", Provider: "huawei_cloud",
		Status: domain.SyncBatchStatusSuccess, StartedAt: time.Now().UTC(),
	})
	out, err := svc.GetBatch(context.Background(), Actor{UserID: "u1"}, "sync-b1")
	if err != nil {
		t.Fatalf("expected batch detail allowed, got %v", err)
	}
	if out.BatchID != "sync-b1" {
		t.Fatalf("unexpected batch %q", out.BatchID)
	}
}

func TestSyncService_GetBatchScopeDenied(t *testing.T) {
	authz := &scopeRuleAuthz{allowedTeams: map[string]bool{"dba": true}}
	svc, batches := newScopedSyncService(authz, &fakeAccountScope{ownerTeam: "sre", regions: []string{"cn-north-4"}}, "sre", []string{"cn-north-4"})
	batches.rows = append(batches.rows, domain.SyncBatch{
		BatchID: "sync-b2", IntegrationAccountID: "acc-scope", Provider: "huawei_cloud",
		Status: domain.SyncBatchStatusSuccess, StartedAt: time.Now().UTC(),
	})
	_, err := svc.GetBatch(context.Background(), Actor{UserID: "u1"}, "sync-b2")
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("expected permission denied, got %v", err)
	}
}

// listCaptureBatchRepo 包装 fakeSyncBatchRepo 捕获 List 过滤参数与调用次数。
type listCaptureBatchRepo struct {
	*fakeSyncBatchRepo
	calls      int
	lastFilter domain.SyncBatchFilter
}

func (r *listCaptureBatchRepo) List(ctx context.Context, filter domain.SyncBatchFilter) ([]domain.SyncBatch, int64, error) {
	r.calls++
	r.lastFilter = filter
	return r.fakeSyncBatchRepo.List(ctx, filter)
}

func newListScopeService(authz *scopeRuleAuthz) (*SyncService, *listCaptureBatchRepo) {
	inner := &fakeSyncBatchRepo{}
	batches := &listCaptureBatchRepo{fakeSyncBatchRepo: inner}
	svc := NewSyncService(&fakeAppRepo{apps: map[string]domain.Application{}}, &fakeResRepo{}, batches, &fakeDiscoveryPort{}, &fakeIntegrationAccountPort{}, nil)
	svc.SetDataScope(authz, &fakeAccountScope{})
	return svc, batches
}

func TestSyncService_ListBatchesScopeHasAll(t *testing.T) {
	// 无数据范围或 all 范围：不按 owner_team 过滤。
	authz := &scopeRuleAuthz{listHasAll: true}
	svc, batches := newListScopeService(authz)
	if _, _, err := svc.ListBatches(context.Background(), Actor{UserID: "u1"}, ListSyncBatchesQuery{}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if batches.calls != 1 {
		t.Fatalf("expected repo list called once, got %d", batches.calls)
	}
	if len(batches.lastFilter.OwnerTeams) != 0 {
		t.Fatalf("expected no owner team filter for hasAll, got %v", batches.lastFilter.OwnerTeams)
	}
}

func TestSyncService_ListBatchesScopeTeamFiltered(t *testing.T) {
	authz := &scopeRuleAuthz{listTeams: []string{"sre", "ops"}}
	svc, batches := newListScopeService(authz)
	if _, _, err := svc.ListBatches(context.Background(), Actor{UserID: "u1"}, ListSyncBatchesQuery{}); err != nil {
		t.Fatalf("list: %v", err)
	}
	got := batches.lastFilter.OwnerTeams
	if len(got) != 2 || got[0] != "sre" || got[1] != "ops" {
		t.Fatalf("expected owner team filter [sre ops], got %v", got)
	}
}

func TestSyncService_ListBatchesScopeRegionOnlyEmpty(t *testing.T) {
	// region-only 范围无法映射到 owner_team 集合：返回空列表且不查仓储。
	authz := &scopeRuleAuthz{listTeams: nil, listHasAll: false}
	svc, batches := newListScopeService(authz)
	items, total, err := svc.ListBatches(context.Background(), Actor{UserID: "u1"}, ListSyncBatchesQuery{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 0 || len(items) != 0 {
		t.Fatalf("expected empty list for region-only scope, got total=%d items=%d", total, len(items))
	}
	if batches.calls != 0 {
		t.Fatalf("expected repo not called for empty team set, got %d calls", batches.calls)
	}
}

func TestSyncService_ListBatchesScopeGuardMissing(t *testing.T) {
	svc := NewSyncService(&fakeAppRepo{apps: map[string]domain.Application{}}, &fakeResRepo{}, &fakeSyncBatchRepo{}, &fakeDiscoveryPort{}, &fakeIntegrationAccountPort{}, nil)
	_, _, err := svc.ListBatches(context.Background(), Actor{UserID: "u1"}, ListSyncBatchesQuery{})
	if apperr.CodeOf(err) != apperr.CodeUnavailable {
		t.Fatalf("expected fail-closed unavailable, got %v", err)
	}
}
