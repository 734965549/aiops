package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

// TestSyncService_ReapExpiredBatches 校验周期 reaper 单轮行为：
// 过期 running 批次被回收为 failed 并写 sync_reaped 审计（actor 还原原操作者），
// 未过期批次不受影响；无过期批次时不写审计。
func TestSyncService_ReapExpiredBatches(t *testing.T) {
	batches := &fakeSyncBatchRepo{}
	expired := time.Now().UTC().Add(-1 * time.Minute)
	live := time.Now().UTC().Add(4 * time.Minute)
	batches.appendRow(domain.SyncBatch{
		BatchID: "sync-expired", IntegrationAccountID: "acc-a", Provider: "huawei_cloud",
		Status: domain.SyncBatchStatusRunning, StartedAt: time.Now().UTC().Add(-20 * time.Minute),
		LeaseExpiresAt: &expired, TriggeredBy: "u-owner",
	})
	batches.appendRow(domain.SyncBatch{
		BatchID: "sync-live", IntegrationAccountID: "acc-b", Provider: "huawei_cloud",
		Status: domain.SyncBatchStatusRunning, StartedAt: time.Now().UTC(),
		LeaseExpiresAt: &live, TriggeredBy: "u-other",
	})
	audit := &capturingAssetAudit{}
	svc := NewSyncService(&fakeAppRepo{apps: map[string]domain.Application{}}, &fakeResRepo{}, batches, &fakeDiscoveryPort{}, &fakeIntegrationAccountPort{}, audit)

	svc.reapExpiredBatches(context.Background())

	row, ok := batches.rowSnapshot("sync-expired")
	if !ok {
		t.Fatalf("expected reaped batch to remain in repo")
	}
	if row.Status != domain.SyncBatchStatusFailed {
		t.Fatalf("expected expired batch failed, got %s", row.Status)
	}
	if row.LeaseExpiresAt != nil {
		t.Fatalf("expected lease cleared, got %v", row.LeaseExpiresAt)
	}
	liveRow, _ := batches.rowSnapshot("sync-live")
	if liveRow.Status != domain.SyncBatchStatusRunning {
		t.Fatalf("live batch must stay running, got %s", liveRow.Status)
	}

	if len(audit.rows) != 1 {
		t.Fatalf("expected one sync_reaped audit, got %d", len(audit.rows))
	}
	rec := audit.rows[0]
	if rec.Action != AuditAssetSyncReaped || rec.ResourceID != "sync-expired" || rec.UserID != "u-owner" {
		t.Fatalf("unexpected reap audit: %+v", rec)
	}
	if rec.Payload["account_id"] != "acc-a" || rec.Payload["triggered_by"] != "u-owner" {
		t.Fatalf("unexpected reap audit payload: %+v", rec.Payload)
	}

	// 第二轮无过期批次：重复扫描不写审计（依赖原子 UPDATE 防重的语义在仓储层覆盖）。
	svc.reapExpiredBatches(context.Background())
	if len(audit.rows) != 1 {
		t.Fatalf("expected no additional audit on idempotent re-scan, got %d", len(audit.rows))
	}
}

// TestSyncService_StartReaperLifecycle 校验 reaper goroutine 随 shutdownCtx 取消退出并被 Wait 收编。
func TestSyncService_StartReaperLifecycle(t *testing.T) {
	batches := &fakeSyncBatchRepo{}
	svc := NewSyncService(&fakeAppRepo{apps: map[string]domain.Application{}}, &fakeResRepo{}, batches, &fakeDiscoveryPort{}, &fakeIntegrationAccountPort{}, nil)

	ctx, cancel := context.WithCancel(context.Background())
	svc.SetLifecycle(ctx)
	svc.StartReaper(time.Hour) // 大间隔：只验证启动/退出，不依赖周期触发

	cancel()
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer waitCancel()
	if !svc.WaitContext(waitCtx) {
		t.Fatalf("reaper goroutine did not exit after shutdown cancel")
	}
}
