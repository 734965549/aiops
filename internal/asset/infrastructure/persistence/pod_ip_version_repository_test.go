package persistence

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// 这些用例需要真实 PostgreSQL（部分唯一索引、GREATEST、行锁）；数据库不可用时跳过。
func newPodVersionTestRepo(t *testing.T) (*PodIPVersionRepository, *gorm.DB, domain.PodIPVersion) {
	t.Helper()
	db := openAssetTestPostgres(t)
	base := domain.PodIPVersion{
		IntegrationAccountID: "acc-" + uuid.NewString()[:8],
		ClusterResourceID:    uuid.NewString(),
		CloudClusterID:       "cluster-test",
	}
	t.Cleanup(func() {
		db.Where("integration_account_id = ?", base.IntegrationAccountID).Delete(&podIPVersionModel{})
	})
	return NewPodIPVersionRepository(db), db, base
}

func TestPodIPVersionReconcileAndFindByIP(t *testing.T) {
	repo, _, base := newPodVersionTestRepo(t)
	ctx := context.Background()
	t0 := time.Now().UTC().Truncate(time.Second).Add(-10 * time.Minute)

	res, err := repo.ReconcileCluster(ctx, base, []domain.ObservedPod{
		{Namespace: "prod", Name: "usage-1", UID: "uid-1", IP: "10.51.12.7", Phase: "Running", WorkloadKind: "Deployment", WorkloadName: "usage", NodeName: "n1"},
		{Namespace: "prod", Name: "usage-2", UID: "uid-2", IP: "10.51.12.8", Phase: "Running", WorkloadKind: "Deployment", WorkloadName: "usage"},
	}, t0)
	if err != nil || res.Inserted != 2 || res.Touched != 0 || res.Closed != 0 {
		t.Fatalf("first observation: %+v err=%v", res, err)
	}
	// 第二次观测：uid-1 仍在（元数据不变），uid-2 消失，uid-3 复用 uid-2 的 IP。
	t1 := t0.Add(time.Minute)
	res, err = repo.ReconcileCluster(ctx, base, []domain.ObservedPod{
		{Namespace: "prod", Name: "usage-1", UID: "uid-1", IP: "10.51.12.7", Phase: "Running", WorkloadKind: "Deployment", WorkloadName: "usage", NodeName: "n1"},
		{Namespace: "prod", Name: "billing-9", UID: "uid-3", IP: "10.51.12.8", Phase: "Running", WorkloadKind: "StatefulSet", WorkloadName: "billing"},
	}, t1)
	if err != nil || res.Inserted != 1 || res.Touched != 1 || res.Closed != 1 {
		t.Fatalf("second observation: %+v err=%v", res, err)
	}

	// IP 被复用：t0+30s 时 10.51.12.8 属于 usage。确切释放点只知道发生在
	// t0 最后一次正向观测与 t1 缺席观测之间，因此旧版本按契约覆盖到 deleted_at=t1。
	before, err := repo.FindByIPAt(ctx, base.IntegrationAccountID, "10.51.12.8", t0.Add(30*time.Second), 0)
	if err != nil || len(before) != 1 || before[0].WorkloadName != "usage" || before[0].DeletedAt == nil {
		t.Fatalf("reused ip before takeover: %+v err=%v", before, err)
	}
	// 开放版本的右端是 last_seen_at 而不是“当前时间”：刚接管的新版本在 t1 只有一次
	// 正向观测，零容差查询 t1+30s 因此不命中。下一次正向观测把 last_seen_at 推进到 t2 后，
	// t1+30s 才落在 billing 已连续确认的存活区间内。
	unconfirmed, err := repo.FindByIPAt(ctx, base.IntegrationAccountID, "10.51.12.8", t1.Add(30*time.Second), 0)
	if err != nil || len(unconfirmed) != 0 {
		t.Fatalf("open version must not extend beyond last positive observation without slack: %+v err=%v", unconfirmed, err)
	}
	t2 := t1.Add(time.Minute)
	res, err = repo.ReconcileCluster(ctx, base, []domain.ObservedPod{
		{Namespace: "prod", Name: "usage-1", UID: "uid-1", IP: "10.51.12.7", Phase: "Running", WorkloadKind: "Deployment", WorkloadName: "usage", NodeName: "n1"},
		{Namespace: "prod", Name: "billing-9", UID: "uid-3", IP: "10.51.12.8", Phase: "Running", WorkloadKind: "StatefulSet", WorkloadName: "billing"},
	}, t2)
	if err != nil || res.Inserted != 0 || res.Touched != 2 || res.Closed != 0 {
		t.Fatalf("third observation: %+v err=%v", res, err)
	}
	after, err := repo.FindByIPAt(ctx, base.IntegrationAccountID, "10.51.12.8", t1.Add(30*time.Second), 0)
	if err != nil || len(after) != 1 || after[0].WorkloadName != "billing" || after[0].DeletedAt != nil {
		t.Fatalf("reused ip after confirmed takeover: %+v err=%v", after, err)
	}
	// 跨账号不可见。
	other, err := repo.FindByIPAt(ctx, "acc-other", "10.51.12.8", t1, time.Minute)
	if err != nil || len(other) != 0 {
		t.Fatalf("account isolation: %+v err=%v", other, err)
	}
	// 容差让边界时刻同时命中新旧两版本：调用方据此判歧义。
	boundary, err := repo.FindByIPAt(ctx, base.IntegrationAccountID, "10.51.12.8", t1, 5*time.Second)
	if err != nil || len(boundary) != 2 {
		t.Fatalf("boundary with slack must surface both versions: %+v err=%v", boundary, err)
	}
	latest, ok, err := repo.LatestObservedAt(ctx, base.IntegrationAccountID)
	if err != nil || !ok || !latest.Equal(t2) {
		t.Fatalf("latest observed: %v %v err=%v", latest, ok, err)
	}
}

func TestPodIPVersionConcurrentOpenVersionIsUniquePerPod(t *testing.T) {
	repo, db, base := newPodVersionTestRepo(t)
	ctx := context.Background()
	now := time.Now().UTC()
	pod := domain.ObservedPod{Namespace: "prod", Name: "p", UID: "uid-x", IP: "10.1.1.1", Phase: "Running"}
	for i := 0; i < 3; i++ {
		if _, err := repo.ReconcileCluster(ctx, base, []domain.ObservedPod{pod}, now.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatalf("reconcile %d: %v", i, err)
		}
	}
	var open int64
	db.Model(&podIPVersionModel{}).Where("cluster_resource_id = ? AND deleted_at IS NULL", base.ClusterResourceID).Count(&open)
	if open != 1 {
		t.Fatalf("repeated observation must keep exactly one open version, got %d", open)
	}
}

func TestPodIPVersionPurgeBefore(t *testing.T) {
	repo, db, base := newPodVersionTestRepo(t)
	ctx := context.Background()
	now := time.Now().UTC()
	old := now.Add(-10 * 24 * time.Hour)
	if _, err := repo.ReconcileCluster(ctx, base, []domain.ObservedPod{{Namespace: "n", Name: "gone", UID: "uid-old", IP: "10.2.2.2", Phase: "Running"}}, old); err != nil {
		t.Fatalf("seed old: %v", err)
	}
	// 旧 Pod 消失（关闭于 old+1m），新 Pod 出现。
	if _, err := repo.ReconcileCluster(ctx, base, []domain.ObservedPod{{Namespace: "n", Name: "live", UID: "uid-live", IP: "10.2.2.3", Phase: "Running"}}, old.Add(time.Minute)); err != nil {
		t.Fatalf("close old: %v", err)
	}
	if _, err := repo.ReconcileCluster(ctx, base, []domain.ObservedPod{{Namespace: "n", Name: "live", UID: "uid-live", IP: "10.2.2.3", Phase: "Running"}}, now); err != nil {
		t.Fatalf("refresh live: %v", err)
	}
	purged, err := repo.PurgeBefore(ctx, now.Add(-7*24*time.Hour))
	if err != nil || purged < 1 {
		t.Fatalf("purge: %d err=%v", purged, err)
	}
	var remaining int64
	db.Model(&podIPVersionModel{}).Where("integration_account_id = ?", base.IntegrationAccountID).Count(&remaining)
	if remaining != 1 {
		t.Fatalf("only the live version must remain, got %d", remaining)
	}
}

func TestPodIPVersionRepositoryGuards(t *testing.T) {
	var nilRepo *PodIPVersionRepository
	if _, err := nilRepo.ReconcileCluster(context.Background(), domain.PodIPVersion{}, nil, time.Now()); err == nil {
		t.Fatalf("nil repository must error")
	}
	repo := NewPodIPVersionRepository(nil)
	if _, err := repo.FindByIPAt(context.Background(), "a", "10.0.0.1", time.Now(), 0); err == nil {
		t.Fatalf("repository without db must error")
	}
}
