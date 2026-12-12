package persistence

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/google/uuid"
)

// 需要真实 PostgreSQL（ON CONFLICT 累加表达式、唯一索引）；数据库不可用时跳过。
func TestServiceWorkloadBindingUpsertAccumulatesAndLists(t *testing.T) {
	db := openAssetTestPostgres(t)
	account := "acc-" + uuid.NewString()[:8]
	t.Cleanup(func() { db.Where("integration_account_id = ?", account).Delete(&serviceWorkloadBindingModel{}) })
	repo := NewServiceWorkloadBindingRepository(db)
	ctx := context.Background()
	t0 := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)

	observation := domain.ObservedServiceWorkload{AccountID: account, ServiceName: "usage", Namespace: "billing", WorkloadKind: "Deployment", WorkloadName: "usage-collector", Count: 40}
	if n, err := repo.RecordObservations(ctx, []domain.ObservedServiceWorkload{observation, {AccountID: account, ServiceName: "vm", Count: 3}}, t0); err != nil || n != 1 {
		t.Fatalf("first scan: n=%d err=%v", n, err)
	}
	observation.Count = 2
	if _, err := repo.RecordObservations(ctx, []domain.ObservedServiceWorkload{observation}, t0.Add(30*time.Minute)); err != nil {
		t.Fatalf("second scan: %v", err)
	}
	rows, err := repo.ListByWorkload(ctx, "billing", "Deployment", "usage-collector", t0.Add(-time.Minute))
	if err != nil || len(rows) != 1 {
		t.Fatalf("list: %+v err=%v", rows, err)
	}
	if rows[0].ObservationCount != 42 || !rows[0].FirstSeenAt.Equal(t0) || !rows[0].LastSeenAt.Equal(t0.Add(30*time.Minute)) || rows[0].ServiceName != "usage" {
		t.Fatalf("conflict must accumulate counts, keep first_seen and refresh last_seen: %+v", rows[0])
	}
	if stale, err := repo.ListByWorkload(ctx, "billing", "Deployment", "usage-collector", t0.Add(time.Hour)); err != nil || len(stale) != 0 {
		t.Fatalf("bindings not seen since the cutoff are not returned: %+v err=%v", stale, err)
	}
	if purged, err := repo.PurgeBefore(ctx, t0.Add(time.Hour)); err != nil || purged < 1 {
		t.Fatalf("purge: %d err=%v", purged, err)
	}
}

func TestServiceWorkloadBindingRepositoryGuards(t *testing.T) {
	var nilRepo *ServiceWorkloadBindingRepository
	if _, err := nilRepo.RecordObservations(context.Background(), nil, time.Now()); err == nil {
		t.Fatalf("nil repository must error")
	}
	repo := NewServiceWorkloadBindingRepository(nil)
	if _, err := repo.ListByWorkload(context.Background(), "a", "b", "c", time.Now()); err == nil {
		t.Fatalf("repository without db must error")
	}
}
