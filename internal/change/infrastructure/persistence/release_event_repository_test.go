package persistence

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/change/application"
	"github.com/734965549/aiops/internal/change/domain"
	"github.com/734965549/aiops/pkg/config"
	"github.com/734965549/aiops/pkg/database"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func openChangeTestPostgres(t *testing.T) *gorm.DB {
	t.Helper()
	root := changeRepoRoot(t)
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir repo root: %v", err)
	}
	cfg := config.DatabaseConfig{
		Host:     changeEnvOrDefault("AIOPS_TEST_DATABASE_HOST", "127.0.0.1"),
		Port:     changeEnvIntOrDefault("AIOPS_TEST_DATABASE_PORT", 5432),
		User:     changeEnvOrDefault("AIOPS_TEST_DATABASE_USER", "aiops"),
		Password: changeEnvOrDefault("AIOPS_TEST_DATABASE_PASSWORD", "aiops"),
		Name:     changeEnvOrDefault("AIOPS_TEST_DATABASE_NAME", "aiops"),
		SSLMode:  "disable",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := database.NewPostgres(ctx, cfg, "Asia/Shanghai")
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	t.Cleanup(func() { database.ClosePostgres(db) })
	if err := database.RunMigrations(ctx, db, database.MigrateOptions{Dir: database.ResolveMigrationDir()}); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
	return db
}

func changeRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func changeEnvOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func changeEnvIntOrDefault(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func releaseTestEvent(sourceID, externalID string, startedAt time.Time) *domain.ReleaseEvent {
	return &domain.ReleaseEvent{
		EventID:      "rel-" + uuid.NewString(),
		SourceID:     sourceID,
		ExternalID:   externalID,
		ServiceName:  sourceID,
		Environment:  "test",
		ClusterID:    "cluster-1",
		Namespace:    "prod",
		WorkloadKind: "Deployment",
		WorkloadName: "order",
		ImagesBefore: []string{"repo/app:v1"},
		ImagesAfter:  []string{"repo/app:v2"},
		Kind:         domain.ReleaseKindRelease,
		StartedAt:    startedAt.UTC(),
		Status:       domain.ReleaseStatusRunning,
		Origin:       domain.ReleaseOriginCCE,
		CreatedAt:    startedAt.UTC(),
		UpdatedAt:    startedAt.UTC(),
	}
}

func TestReleaseEventRepositoryPostgres(t *testing.T) {
	db := openChangeTestPostgres(t)
	ctx := context.Background()
	repo := NewReleaseEventRepository(db)
	sourceID := "test-rel-" + uuid.NewString()[:8]
	t.Cleanup(func() {
		db.Exec("DELETE FROM change_release_event WHERE source_id LIKE ?", sourceID+"%")
	})

	started := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	manual := releaseTestEvent(sourceID+"-manual", "manual-1", started)
	manual.ServiceName = sourceID
	manual.Origin = domain.ReleaseOriginManual
	manual.Status = domain.ReleaseStatusSuccess
	manual.Kind = domain.ReleaseKindRestart
	if err := repo.CreateManual(ctx, manual); err != nil {
		t.Fatalf("create manual: %v", err)
	}
	if err := repo.CreateManual(ctx, manual); !errors.Is(err, domain.ErrReleaseEventExists) {
		t.Fatalf("duplicate manual err = %v, want ErrReleaseEventExists", err)
	}

	// UpsertDetected 幂等：首次创建，重复采集不新增；状态只前进。
	future := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	detected := releaseTestEvent(sourceID, "cce:cluster-1:prod:Deployment:order:rev:11", started)
	created, err := repo.UpsertDetected(ctx, detected)
	if err != nil || !created {
		t.Fatalf("first upsert created=%v err=%v", created, err)
	}
	detected.FinishedAt = &future
	detected.Status = domain.ReleaseStatusSuccess
	detected.UpdatedAt = future
	created, err = repo.UpsertDetected(ctx, detected)
	if err != nil || created {
		t.Fatalf("second upsert created=%v err=%v", created, err)
	}
	rows, total, err := repo.List(ctx, application.ReleaseEventFilter{ServiceName: sourceID, StartedFrom: &started})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 2 || len(rows) != 2 {
		t.Fatalf("list total=%d rows=%d, want 2", total, len(rows))
	}
	var loaded *domain.ReleaseEvent
	for i := range rows {
		if rows[i].SourceID == sourceID {
			loaded = &rows[i]
		}
	}
	if loaded == nil || loaded.Status != domain.ReleaseStatusSuccess || loaded.FinishedAt == nil || loaded.ImagesAfter[0] != "repo/app:v2" {
		t.Fatalf("loaded detected event = %+v", loaded)
	}

	// 终态不可回退：failed 之后 success 不得生效。
	failedEvent := releaseTestEvent(sourceID, "cce:cluster-1:prod:Deployment:order:rev:12", started.Add(time.Hour))
	if _, err := repo.UpsertDetected(ctx, failedEvent); err != nil {
		t.Fatalf("upsert failed event: %v", err)
	}
	failedAt := future
	updated, err := repo.AdvanceStatus(ctx, sourceID, failedEvent.ExternalID, domain.ReleaseStatusFailed, &failedAt, future)
	if err != nil || !updated {
		t.Fatalf("advance to failed updated=%v err=%v", updated, err)
	}
	updated, err = repo.AdvanceStatus(ctx, sourceID, failedEvent.ExternalID, domain.ReleaseStatusSuccess, &failedAt, future)
	if err != nil || updated {
		t.Fatalf("terminal transition should be ignored: updated=%v err=%v", updated, err)
	}

	// 过滤：origin/kind/status/时间范围/分页。
	manualRows, manualTotal, err := repo.List(ctx, application.ReleaseEventFilter{
		ServiceName: sourceID, Origin: string(domain.ReleaseOriginManual), Kind: string(domain.ReleaseKindRestart),
		Status: string(domain.ReleaseStatusSuccess), Limit: 10, Offset: 0,
	})
	if err != nil || manualTotal != 1 || len(manualRows) != 1 || manualRows[0].ExternalID != "manual-1" {
		t.Fatalf("manual filter total=%d rows=%+v err=%v", manualTotal, manualRows, err)
	}
	before := started.Add(-time.Hour)
	after := started.Add(time.Hour)
	windowRows, windowTotal, err := repo.List(ctx, application.ReleaseEventFilter{ServiceName: sourceID, StartedFrom: &before, StartedTo: &after, Limit: 1, Offset: 0})
	if err != nil || windowTotal != 3 || len(windowRows) != 1 {
		t.Fatalf("window filter total=%d rows=%d err=%v", windowTotal, len(windowRows), err)
	}
}

func TestReleaseWorkloadStateRepositoryPostgres(t *testing.T) {
	db := openChangeTestPostgres(t)
	ctx := context.Background()
	repo := NewReleaseWorkloadStateRepository(db)
	clusterID := "test-cluster-" + uuid.NewString()[:8]
	t.Cleanup(func() { db.Exec("DELETE FROM change_release_workload_state WHERE cloud_cluster_id = ?", clusterID) })

	observed := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	state := domain.ReleaseWorkloadState{
		IntegrationAccountID: "acc-1", Region: "r1", CloudClusterID: clusterID,
		Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "order",
		ActiveRevision: "10", ActiveReplicaSet: "order-rs-10",
		Images: []string{"repo/app:v1"}, ImageDigests: []string{"sha256:aaa"},
		ObservedAt: observed,
	}
	if err := repo.UpsertStates(ctx, []domain.ReleaseWorkloadState{state}); err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	state.ActiveRevision = "11"
	state.ActiveReplicaSet = "order-rs-11"
	state.Images = []string{"repo/app:v2"}
	state.ImageDigests = []string{"sha256:bbb"}
	state.ObservedAt = observed.Add(2 * time.Minute)
	if err := repo.UpsertStates(ctx, []domain.ReleaseWorkloadState{state}); err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	states, err := repo.ListByCluster(ctx, "acc-1", "r1", clusterID)
	if err != nil {
		t.Fatalf("list states: %v", err)
	}
	if len(states) != 1 || states[0].ActiveRevision != "11" || states[0].ActiveReplicaSet != "order-rs-11" ||
		len(states[0].Images) != 1 || states[0].Images[0] != "repo/app:v2" || states[0].ImageDigests[0] != "sha256:bbb" ||
		!states[0].ObservedAt.Equal(observed.Add(2*time.Minute)) {
		t.Fatalf("states = %+v", states)
	}
}

func TestReleaseSyncLeaseRepositoryPostgres(t *testing.T) {
	db := openChangeTestPostgres(t)
	ctx := context.Background()
	repo := NewReleaseSyncLeaseRepository(db)
	sourceID := "test-lease-" + uuid.NewString()[:8]
	t.Cleanup(func() { db.Exec("DELETE FROM change_release_sync_lease WHERE source_id = ?", sourceID) })

	acquired, err := repo.Acquire(ctx, sourceID, "instance-a", time.Minute)
	if err != nil || !acquired {
		t.Fatalf("acquire first: %v %v", acquired, err)
	}
	acquired, err = repo.Acquire(ctx, sourceID, "instance-b", time.Minute)
	if err != nil || acquired {
		t.Fatalf("acquire other while held: acquired=%v err=%v", acquired, err)
	}
	ok, err := repo.MarkResult(ctx, sourceID, "instance-b", time.Now().UTC(), true, "")
	if err != nil || ok {
		t.Fatalf("mark result by non-owner should fail: ok=%v err=%v", ok, err)
	}
	at := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	ok, err = repo.MarkResult(ctx, sourceID, "instance-a", at, true, "")
	if err != nil || !ok {
		t.Fatalf("mark result success: ok=%v err=%v", ok, err)
	}
	fresh, err := repo.Freshness(ctx, sourceID)
	if err != nil || fresh == nil || fresh.LastSuccessAt == nil || !fresh.LastSuccessAt.Equal(at) || fresh.LastError != "" {
		t.Fatalf("freshness after success = %+v err=%v", fresh, err)
	}
	ok, err = repo.MarkResult(ctx, sourceID, "instance-a", at.Add(time.Minute), false, strings.Repeat("x", 600))
	if err != nil || !ok {
		t.Fatalf("mark result failure: ok=%v err=%v", ok, err)
	}
	fresh, err = repo.Freshness(ctx, sourceID)
	if err != nil || fresh == nil || len([]rune(fresh.LastError)) != 500 || fresh.LastSuccessAt == nil || !fresh.LastSuccessAt.Equal(at) {
		t.Fatalf("freshness after failure = %+v err=%v", fresh, err)
	}
	if err := repo.Release(ctx, sourceID, "instance-a"); err != nil {
		t.Fatalf("release: %v", err)
	}
	acquired, err = repo.Acquire(ctx, sourceID, "instance-b", time.Minute)
	if err != nil || !acquired {
		t.Fatalf("acquire after release: acquired=%v err=%v", acquired, err)
	}
	_ = fmt.Sprintf
}
