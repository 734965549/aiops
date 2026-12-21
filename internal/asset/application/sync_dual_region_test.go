package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// TestSyncService_DualRegionScopesAndIndependentStale 双区域集成验证（多区域收口）：
// 两个 region + 两个 project_id——逐 region 摘要进入 summary.scopes、stale 按 region 独立判定。
func TestSyncService_DualRegionScopesAndIndependentStale(t *testing.T) {
	appID := cloudApplicationID("acc-fake")
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"cloud": {ID: appID, Name: "huawei_cloud-cloud", Environment: "cloud"},
	}}
	syncedAt := time.Now().UTC().Add(-time.Hour)
	batches := &fakeSyncBatchRepo{}
	resources := &fakeResRepo{leaseOwned: batches.isLeaseOwned, rows: []domain.Resource{
		{
			ID: "south-keep", ApplicationID: appID, Name: "south-ecs-keep",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-fake",
			CloudResourceType: "ecs", CloudResourceID: "south-ecs-1", Region: "cn-south-1",
			SyncStatus: domain.SyncStatusActive, SyncBatchID: "sync-old", LastSyncedAt: &syncedAt,
		},
		{
			ID: "south-gone", ApplicationID: appID, Name: "south-ecs-gone",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-fake",
			CloudResourceType: "ecs", CloudResourceID: "south-ecs-gone", Region: "cn-south-1",
			SyncStatus: domain.SyncStatusActive, SyncBatchID: "sync-old", LastSyncedAt: &syncedAt,
		},
		{
			ID: "north-gone", ApplicationID: appID, Name: "north-ecs-gone",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-fake",
			CloudResourceType: "ecs", CloudResourceID: "north-ecs-gone", Region: "cn-north-4",
			SyncStatus: domain.SyncStatusActive, SyncBatchID: "sync-old", LastSyncedAt: &syncedAt,
		},
	}}
	discovery := &fakeDiscoveryPort{
		resources: []obsdomain.CloudResource{
			{ResourceID: "res-south-ecs", Name: "south-ecs-keep", Type: "ecs", Region: "cn-south-1", Status: "running", ProviderRef: "south-ecs-1"},
			{ResourceID: "res-north-ecs", Name: "north-ecs-new", Type: "ecs", Region: "cn-north-4", Status: "running", ProviderRef: "north-ecs-1"},
		},
		// 逐 region 不同 project_id（region_projects 命中 vs 顶层回落）。
		fullSummaryByRegion: map[string]*obsapp.CloudSyncSummary{
			"cn-south-1": {ProjectID: "pid-south", ProjectIDSource: "explicit", SyncMode: "native", SuccessfulTypes: []string{"ecs"}},
			"cn-north-4": {ProjectID: "pid-fallback", ProjectIDSource: "fallback", SyncMode: "native", SuccessfulTypes: []string{"ecs"}},
		},
	}
	accounts := &fakeIntegrationAccountPort{
		account: &SyncAccountSnapshot{
			AccountID: "acc-fake", Provider: "huawei_cloud", Regions: []string{"cn-south-1", "cn-north-4"}, Enabled: true,
			ProjectID:   "pid-fallback",
			ExtraConfig: []byte(`{"sync_mode":"native","region_projects":[{"region":"cn-south-1","project_id":"pid-south"}]}`),
		},
	}
	svc := newTestSyncService(apps, resources, batches, discovery, accounts, nil)
	out, err := svc.TriggerSync(context.Background(), Actor{UserID: "u1"}, TriggerSyncInput{AccountID: "acc-fake"})
	if err != nil {
		t.Fatalf("TriggerSync: %v", err)
	}
	svc.Wait()
	final, err := batches.GetByID(context.Background(), out.BatchID)
	if err != nil {
		t.Fatalf("load final batch: %v", err)
	}
	if final.Status != domain.SyncBatchStatusSuccess {
		t.Fatalf("expected success, got %s message=%q", final.Status, final.Message)
	}
	// stale 独立：south-gone 与 north-gone 各自按 region 判定，south-keep 保持 active。
	statusByID := map[string]string{}
	for _, row := range resources.rows {
		statusByID[row.ID] = row.SyncStatus
	}
	if statusByID["south-keep"] != domain.SyncStatusActive {
		t.Fatalf("re-discovered row must stay active, got %s", statusByID["south-keep"])
	}
	if statusByID["south-gone"] != domain.SyncStatusStale {
		t.Fatalf("missing row in succeeded region cn-south-1 must go stale, got %s", statusByID["south-gone"])
	}
	if statusByID["north-gone"] != domain.SyncStatusStale {
		t.Fatalf("missing row in succeeded region cn-north-4 must go stale independently, got %s", statusByID["north-gone"])
	}
	// summary.scopes 双区域各带正确 project_id 与 project_id_source。
	dto := toSyncBatchDTO(*final)
	if dto.Summary == nil {
		t.Fatal("summary missing")
	}
	scopeByRegion := map[string]SyncBatchScopeSummaryDTO{}
	for _, scope := range dto.Summary.Scopes {
		scopeByRegion[scope.Region] = scope
	}
	south, ok := scopeByRegion["cn-south-1"]
	if !ok {
		t.Fatalf("scopes missing cn-south-1: %+v", dto.Summary.Scopes)
	}
	if south.ProjectID != "pid-south" || south.ProjectIDSource != "explicit" {
		t.Fatalf("south scope = %+v", south)
	}
	north, ok := scopeByRegion["cn-north-4"]
	if !ok {
		t.Fatalf("scopes missing cn-north-4: %+v", dto.Summary.Scopes)
	}
	if north.ProjectID != "pid-fallback" || north.ProjectIDSource != "fallback" {
		t.Fatalf("north scope = %+v", north)
	}
}

// TestSyncService_DualRegionFailureIsolation 双区域失败隔离：cn-north-4 扫描失败不影响
// cn-south-1 入库与 stale；失败 region 的资产不做任何 stale（扫描非权威）；批次 partial；
// 失败 region 的 scope 明细同样携带 planned project_id/project_id_source。
func TestSyncService_DualRegionFailureIsolation(t *testing.T) {
	appID := cloudApplicationID("acc-fake")
	apps := &fakeAppRepo{apps: map[string]domain.Application{
		"cloud": {ID: appID, Name: "huawei_cloud-cloud", Environment: "cloud"},
	}}
	syncedAt := time.Now().UTC().Add(-time.Hour)
	batches := &fakeSyncBatchRepo{}
	resources := &fakeResRepo{leaseOwned: batches.isLeaseOwned, rows: []domain.Resource{
		{
			ID: "south-gone", ApplicationID: appID, Name: "south-ecs-gone",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-fake",
			CloudResourceType: "ecs", CloudResourceID: "south-ecs-gone", Region: "cn-south-1",
			SyncStatus: domain.SyncStatusActive, SyncBatchID: "sync-old", LastSyncedAt: &syncedAt,
		},
		{
			ID: "north-keep", ApplicationID: appID, Name: "north-ecs",
			Source: domain.ResourceSourceCloudSync, IntegrationAccountID: "acc-fake",
			CloudResourceType: "ecs", CloudResourceID: "north-ecs-gone", Region: "cn-north-4",
			SyncStatus: domain.SyncStatusActive, SyncBatchID: "sync-old", LastSyncedAt: &syncedAt,
		},
	}}
	discovery := &fakeDiscoveryPort{
		resources: []obsdomain.CloudResource{
			{ResourceID: "res-south-ecs", Name: "south-ecs-new", Type: "ecs", Region: "cn-south-1", Status: "running", ProviderRef: "south-ecs-1"},
		},
		fullSummaryByRegion: map[string]*obsapp.CloudSyncSummary{
			"cn-south-1": {ProjectID: "pid-south", ProjectIDSource: "explicit", SyncMode: "native", SuccessfulTypes: []string{"ecs"}},
		},
		errors: map[string]error{
			"cn-north-4/": apperr.New(apperr.CodeUnavailable, "north api unavailable"),
		},
	}
	accounts := &fakeIntegrationAccountPort{
		account: &SyncAccountSnapshot{
			AccountID: "acc-fake", Provider: "huawei_cloud", Regions: []string{"cn-south-1", "cn-north-4"}, Enabled: true,
			ProjectID:   "pid-fallback",
			ExtraConfig: []byte(`{"sync_mode":"native","region_projects":[{"region":"cn-south-1","project_id":"pid-south"}]}`),
		},
	}
	svc := newTestSyncService(apps, resources, batches, discovery, accounts, nil)
	out, err := svc.TriggerSync(context.Background(), Actor{UserID: "u1"}, TriggerSyncInput{AccountID: "acc-fake"})
	if err != nil {
		t.Fatalf("TriggerSync: %v", err)
	}
	svc.Wait()
	final, err := batches.GetByID(context.Background(), out.BatchID)
	if err != nil {
		t.Fatalf("load final batch: %v", err)
	}
	if final.Status != domain.SyncBatchStatusPartial {
		t.Fatalf("expected partial, got %s message=%q", final.Status, final.Message)
	}
	statusByID := map[string]string{}
	for _, row := range resources.rows {
		statusByID[row.ID] = row.SyncStatus
	}
	// 成功 region 的 stale 照常执行。
	if statusByID["south-gone"] != domain.SyncStatusStale {
		t.Fatalf("succeeded region stale must proceed, got %s", statusByID["south-gone"])
	}
	// 失败 region 不做任何 stale（扫描非权威，行保持 active）。
	if statusByID["north-keep"] != domain.SyncStatusActive {
		t.Fatalf("failed region rows must NOT be staled, got %s", statusByID["north-keep"])
	}
	// 失败 region 的 scope 明细带 planned project_id/project_id_source（fallback）。
	dto := toSyncBatchDTO(*final)
	if dto.Summary == nil {
		t.Fatal("summary missing")
	}
	var northScope *SyncBatchScopeSummaryDTO
	for i, scope := range dto.Summary.Scopes {
		if scope.Region == "cn-north-4" {
			northScope = &dto.Summary.Scopes[i]
		}
	}
	if northScope == nil {
		t.Fatalf("failed region must appear in scopes: %+v", dto.Summary.Scopes)
	}
	if northScope.ProjectID != "pid-fallback" || northScope.ProjectIDSource != "fallback" {
		t.Fatalf("failed region scope must carry planned project resolution, got %+v", northScope)
	}
}
