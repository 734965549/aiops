package persistence

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

// TestResourceRepository_UpsertCCEObservedWorkloads 验证 CCE 观测工作负载自动登记的幂等 upsert：
// 同一云资源唯一键重复写入只更新观测派生字段并保留 resource_id；不同 namespace/工作负载独立成行。
// 需要 Postgres，不可用时跳过。
func TestResourceRepository_UpsertCCEObservedWorkloads(t *testing.T) {
	db := openAssetTestPostgres(t)
	ctx := context.Background()
	appRepo := NewApplicationRepository(db)
	resRepo := NewResourceRepository(db)
	appID := uniqueAssetAppID(t)
	accountID := "acc-cce-" + appID[4:12]
	t.Cleanup(func() {
		db.Exec("DELETE FROM asset_resource WHERE integration_account_id = ? AND source = ?", accountID, domain.ResourceSourceCCEObservation)
		deleteTestApplications(t, db, appID)
	})
	if err := appRepo.Create(ctx, &domain.Application{ID: appID, Name: "cce-obs-app-" + appID[4:12], Environment: "cloud"}); err != nil {
		t.Fatalf("create app: %v", err)
	}
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	base := &domain.Resource{
		ID:                   uniqueAssetResourceID(t),
		ApplicationID:        appID,
		Name:                 "order",
		ResourceType:         "service",
		Namespace:            "prod",
		Source:               domain.ResourceSourceCCEObservation,
		IntegrationAccountID: accountID,
		CloudResourceID:      "cluster-1/prod/Deployment/order",
		CloudResourceType:    "cce_workload",
		Region:               "cn-southwest-2",
		SyncStatus:           domain.SyncStatusActive,
		LastSyncedAt:         &now,
		Labels:               map[string]string{"cluster_id": "cluster-1", "workload_kind": "Deployment", "workload_name": "order"},
		Verified:             true,
		VerificationSource:   domain.VerificationSourceCCEKubeAPI,
		VerifiedAt:           &now,
		TrustLevel:           domain.TrustT3,
	}
	if n, err := resRepo.UpsertCCEObservedWorkloads(ctx, []*domain.Resource{base}); err != nil || n != 1 {
		t.Fatalf("first upsert n=%d err=%v", n, err)
	}
	// 重复写入（不同 resource_id，同云唯一键）：只更新名称/labels/时间并保留原 resource_id。
	updated := *base
	updated.ID = uniqueAssetResourceID(t)
	updated.Name = "order-v2"
	updated.Labels = map[string]string{"cluster_id": "cluster-1", "workload_kind": "Deployment", "workload_name": "order", "extra": "1"}
	updated.LastSyncedAt = &now
	updated.VerifiedAt = &now
	if n, err := resRepo.UpsertCCEObservedWorkloads(ctx, []*domain.Resource{&updated}); err != nil || n != 1 {
		t.Fatalf("second upsert n=%d err=%v", n, err)
	}
	var row resourceModel
	if err := db.Where("integration_account_id = ? AND cloud_resource_type = ? AND cloud_resource_id = ? AND region = ? AND source = ?",
		accountID, "cce_workload", "cluster-1/prod/Deployment/order", "cn-southwest-2", domain.ResourceSourceCCEObservation).First(&row).Error; err != nil {
		t.Fatalf("load upserted row: %v", err)
	}
	if row.ResourceID != base.ID {
		t.Fatalf("resource_id = %s, want preserved %s", row.ResourceID, base.ID)
	}
	if row.Name != "order-v2" || row.ResourceType != "service" || row.Namespace != "prod" || !row.Verified || row.VerificationSource != domain.VerificationSourceCCEKubeAPI || row.TrustLevel != domain.TrustT3 {
		t.Fatalf("updated row = %+v", row)
	}
	var count int64
	if err := db.Model(&resourceModel{}).Where("integration_account_id = ? AND cloud_resource_type = ? AND cloud_resource_id = ? AND region = ? AND source = ?",
		accountID, "cce_workload", "cluster-1/prod/Deployment/order", "cn-southwest-2", domain.ResourceSourceCCEObservation).Count(&count).Error; err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if count != 1 {
		t.Fatalf("rows = %d, want 1", count)
	}
	// 另一个工作负载独立成行。
	other := *base
	other.ID = uniqueAssetResourceID(t)
	other.CloudResourceID = "cluster-1/prod/StatefulSet/mysql"
	other.Name = "mysql"
	other.Labels = map[string]string{"cluster_id": "cluster-1"}
	if n, err := resRepo.UpsertCCEObservedWorkloads(ctx, []*domain.Resource{&other}); err != nil || n != 1 {
		t.Fatalf("other upsert n=%d err=%v", n, err)
	}
	if err := db.Model(&resourceModel{}).Where("integration_account_id = ? AND source = ?", accountID, domain.ResourceSourceCCEObservation).Count(&count).Error; err != nil {
		t.Fatalf("count all: %v", err)
	}
	if count != 2 {
		t.Fatalf("total rows = %d, want 2", count)
	}
}
