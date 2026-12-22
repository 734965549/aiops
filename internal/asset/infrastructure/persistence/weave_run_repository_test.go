package persistence

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
	"github.com/google/uuid"
)

// 编织批次仓储 PG 集成测试（migration 0120，W3）。
// 本机 PG 不可用时按既有机制 skip（openAssetTestPostgres），需 dev 环境实跑一轮。

func TestWeaveRunRepositoryLifecycle(t *testing.T) {
	db := openAssetTestPostgres(t)
	ctx := context.Background()
	runID := uuid.NewString()
	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM asset_topology_weave_run WHERE run_id = ?", runID).Error
	})

	repo := NewWeaveRunRepository(db)
	started := time.Now().UTC().Truncate(time.Second)
	run := &domain.TopologyWeaveRun{
		RunID: runID, TriggerType: domain.WeaveRunTriggerManual,
		Status: domain.WeaveRunStatusRunning, TriggeredBy: "user-1",
		StartedAt: started,
	}
	if err := repo.Create(ctx, run); err != nil {
		t.Fatalf("create run: %v", err)
	}
	if run.CreatedAt.IsZero() || run.UpdatedAt.IsZero() {
		t.Fatal("gorm hooks should maintain timestamps")
	}
	// run_id 唯一约束。
	dup := *run
	if err := repo.Create(ctx, &dup); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("expected unique conflict, got %v", err)
	}

	// 全计数器字段往返。
	finished := started.Add(time.Minute)
	run.Status = domain.WeaveRunStatusSuccess
	run.ProviderID = "p-1"
	run.Model = "m-1"
	run.ResourceCount = 42
	run.BatchCount = 3
	run.BatchOffset = 2
	run.BatchesCompleted = 2
	run.BatchesFailed = 1
	run.BatchesCapped = 4
	run.TokensUsed = 9000
	run.EdgesVerified = 5
	run.EdgesInferred = 3
	run.EdgesHypothesis = 7
	run.EdgesDroppedInvalid = 2
	run.EdgesConflictYield = 1
	run.EdgesAlreadyPresent = 6
	run.FinishedAt = &finished
	if err := repo.Update(ctx, run); err != nil {
		t.Fatalf("update run: %v", err)
	}
	loaded, err := repo.GetByID(ctx, runID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if loaded.Status != domain.WeaveRunStatusSuccess || loaded.ProviderID != "p-1" || loaded.Model != "m-1" {
		t.Fatalf("status/model roundtrip wrong: %+v", loaded)
	}
	if loaded.ResourceCount != 42 || loaded.BatchCount != 3 || loaded.BatchOffset != 2 || loaded.BatchesCapped != 4 || loaded.TokensUsed != 9000 {
		t.Fatalf("scale counters roundtrip wrong: %+v", loaded)
	}
	if loaded.EdgesVerified != 5 || loaded.EdgesInferred != 3 || loaded.EdgesHypothesis != 7 ||
		loaded.EdgesDroppedInvalid != 2 || loaded.EdgesConflictYield != 1 || loaded.EdgesAlreadyPresent != 6 {
		t.Fatalf("edge counters roundtrip wrong: %+v", loaded)
	}
	if loaded.FinishedAt == nil {
		t.Fatal("finished_at should roundtrip")
	}
	if loaded.TriggeredBy != "user-1" || loaded.TriggerType != domain.WeaveRunTriggerManual {
		t.Fatalf("trigger fields roundtrip wrong: %+v", loaded)
	}

	// 不存在的行更新返回 ErrNotFound。
	ghost := *run
	ghost.RunID = uuid.NewString()
	if err := repo.Update(ctx, &ghost); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected not found on ghost update, got %v", err)
	}

	// 列表分页与状态过滤。
	runs, total, err := repo.List(ctx, domain.WeaveRunFilter{Status: domain.WeaveRunStatusSuccess, Limit: 10})
	if err != nil || total < 1 {
		t.Fatalf("list: total=%d err=%v", total, err)
	}
	found := false
	for _, item := range runs {
		if item.RunID == runID {
			found = true
		}
		if item.Status != domain.WeaveRunStatusSuccess {
			t.Fatalf("status filter leaked row: %+v", item)
		}
	}
	if !found {
		t.Fatal("completed run not in success-filtered list")
	}
}

// TestWeaveRunRepositoryLatestFinishedByTrigger 校验周期轮转游标读取：
// 取最近已结束批次、排除当前运行批次、跳过 running 批次。
func TestWeaveRunRepositoryLatestFinishedByTrigger(t *testing.T) {
	db := openAssetTestPostgres(t)
	ctx := context.Background()
	triggerType := "periodic-test-" + uuid.NewString()
	firstID := uuid.NewString()
	secondID := uuid.NewString()
	runningID := uuid.NewString()
	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM asset_topology_weave_run WHERE run_id IN (?, ?, ?)", firstID, secondID, runningID).Error
	})
	repo := NewWeaveRunRepository(db)
	started := time.Now().UTC().Truncate(time.Second)
	insert := func(runID string, status string, startedAt time.Time) {
		t.Helper()
		run := &domain.TopologyWeaveRun{
			RunID: runID, TriggerType: triggerType, Status: status,
			StartedAt: startedAt, FinishedAt: func() *time.Time {
				if status == domain.WeaveRunStatusRunning {
					return nil
				}
				finished := startedAt.Add(time.Minute)
				return &finished
			}(),
		}
		if err := repo.Create(ctx, run); err != nil {
			t.Fatalf("create run %s: %v", runID, err)
		}
	}
	insert(firstID, domain.WeaveRunStatusSuccess, started)
	insert(secondID, domain.WeaveRunStatusSuccess, started.Add(time.Hour))
	insert(runningID, domain.WeaveRunStatusRunning, started.Add(2*time.Hour))

	latest, err := repo.LatestFinishedByTrigger(ctx, triggerType, runningID)
	if err != nil {
		t.Fatalf("latest finished: %v", err)
	}
	if latest.RunID != secondID {
		t.Fatalf("latest finished run = %s, want %s (running/current excluded)", latest.RunID, secondID)
	}
	skipped, err := repo.LatestFinishedByTrigger(ctx, triggerType, secondID)
	if err != nil {
		t.Fatalf("latest finished excluding second: %v", err)
	}
	if skipped.RunID != firstID {
		t.Fatalf("latest finished excluding second = %s, want %s", skipped.RunID, firstID)
	}
}

// TestWeaveRunRepositoryMessageTruncation 长摘要按字符截断到列宽 512（中文多字节按 rune 计）。
func TestWeaveRunRepositoryMessageTruncation(t *testing.T) {
	db := openAssetTestPostgres(t)
	ctx := context.Background()
	runID := uuid.NewString()
	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM asset_topology_weave_run WHERE run_id = ?", runID).Error
	})

	repo := NewWeaveRunRepository(db)
	long := make([]rune, 600)
	for i := range long {
		long[i] = '采'
	}
	run := &domain.TopologyWeaveRun{
		RunID: runID, TriggerType: domain.WeaveRunTriggerPeriodic,
		Status: domain.WeaveRunStatusRunning, StartedAt: time.Now().UTC(),
		Message: string(long),
	}
	if err := repo.Create(ctx, run); err != nil {
		t.Fatalf("create run: %v", err)
	}
	if err := repo.Update(ctx, run); err != nil {
		t.Fatalf("update run with long message: %v", err)
	}
	loaded, err := repo.GetByID(ctx, runID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got := len([]rune(loaded.Message)); got != 512 {
		t.Fatalf("message runes = %d, want 512", got)
	}
}

// W5 回滚留痕 PG 集成测试：MarkRolledBack 列往返 + Update 不触碰回滚列的安全边界。
func TestWeaveRunRepositoryMarkRolledBack(t *testing.T) {
	db := openAssetTestPostgres(t)
	ctx := context.Background()
	runID := uuid.NewString()
	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM asset_topology_weave_run WHERE run_id = ?", runID).Error
	})

	repo := NewWeaveRunRepository(db)
	run := &domain.TopologyWeaveRun{
		RunID: runID, TriggerType: domain.WeaveRunTriggerManual,
		Status: domain.WeaveRunStatusSuccess, StartedAt: time.Now().UTC(),
		EdgesVerified: 3,
	}
	if err := repo.Create(ctx, run); err != nil {
		t.Fatalf("create run: %v", err)
	}

	// 标记回滚：列往返。
	stamp := time.Now().UTC()
	if err := repo.MarkRolledBack(ctx, runID, "op-pg", stamp); err != nil {
		t.Fatalf("mark rolled back: %v", err)
	}
	loaded, err := repo.GetByID(ctx, runID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if loaded.RolledBackAt == nil || loaded.RolledBackBy != "op-pg" {
		t.Fatalf("rollback stamp not persisted: %+v", loaded)
	}

	// 关键安全边界：管道收尾的 Update 不得抹掉回滚留痕（内存实体无回滚字段）。
	run.EdgesVerified = 5
	if err := repo.Update(ctx, run); err != nil {
		t.Fatalf("update counters: %v", err)
	}
	after, err := repo.GetByID(ctx, runID)
	if err != nil {
		t.Fatalf("get after update: %v", err)
	}
	if after.EdgesVerified != 5 {
		t.Fatalf("counter update lost")
	}
	if after.RolledBackAt == nil || after.RolledBackBy != "op-pg" {
		t.Fatalf("counter Update must not erase rollback stamp")
	}

	// 不存在批次报 ErrNotFound。
	if err := repo.MarkRolledBack(ctx, "missing", "op", stamp); err == nil {
		t.Fatalf("missing run should error")
	}
}
