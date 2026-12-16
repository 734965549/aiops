package persistence

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/734965549/aiops/internal/execution/domain"
)

// 批次 L5d/L5e/L5f 持久层钉扎：
//   - 无库可跑：录制型 ConnPool 桩断言 SET 子句构成（attempt 随结果落账写回）；
//   - 需 PG（不可用时 skip，与既有集成测试同口径）：编排控制字段往返、带上限认领的
//     原子语义、重试事务的 CAS 同生共死、日志按轮次排序。

func TestStepRepoUpdate_WritesAttemptBack(t *testing.T) {
	db, pool := openRecordingPostgres(t)
	repo := NewStepRepository(db)
	step := &domain.Step{ID: "s1", TaskID: "t1", Status: domain.StepSuccess, Attempt: 3}
	if err := repo.Update(context.Background(), step); err != nil {
		t.Fatalf("update: %v", err)
	}
	if !strings.Contains(pool.lastSQL, `"attempt"`) {
		t.Fatalf("attempt must be part of the SET clause, got: %s", pool.lastSQL)
	}
	found := false
	for _, v := range pool.lastVars {
		if n, ok := v.(int); ok && n == 3 {
			found = true
		}
	}
	if !found {
		t.Fatalf("attempt value 3 must be bound, got %v", pool.lastVars)
	}
}

func TestStepRepoUpdate_HistoricalZeroAttemptNormalizedToOne(t *testing.T) {
	db, pool := openRecordingPostgres(t)
	repo := NewStepRepository(db)
	if err := repo.Update(context.Background(), &domain.Step{ID: "s1", TaskID: "t1", Status: domain.StepRunning}); err != nil {
		t.Fatalf("update: %v", err)
	}
	for _, v := range pool.lastVars {
		if n, ok := v.(int); ok && n == 0 {
			t.Fatalf("a zero attempt must never be written back, got vars %v", pool.lastVars)
		}
	}
}

func seedOrchestrationTask(t *testing.T, taskRepo *TaskRepository, maxParallel int, steps []domain.Step) string {
	t.Helper()
	taskID := uuid.NewString()
	now := time.Now().UTC().Truncate(time.Microsecond)
	task := &domain.Task{
		ID: taskID, Name: "orchestration", SourceType: domain.SourceManual,
		OperationType: domain.OpCommand, RiskLevel: domain.RiskLow, Status: domain.StatusRunning,
		MaxParallel: maxParallel, CreatedAt: now, UpdatedAt: now,
	}
	for i := range steps {
		steps[i].ID = uuid.NewString()
		steps[i].TaskID = taskID
		steps[i].StepOrder = i + 1
		if steps[i].Status == "" {
			steps[i].Status = domain.StepPending
		}
		steps[i].ActionType = "command"
	}
	if err := taskRepo.CreateWithSteps(context.Background(), task, steps); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return taskID
}

func TestStepRepository_IntegrationOrchestrationFieldsRoundTrip(t *testing.T) {
	db := openTestPostgres(t)
	taskRepo, stepRepo := NewTaskRepository(db), NewStepRepository(db)
	steps := []domain.Step{{
		Name: "optional", ContinueOnFail: true,
		Condition: map[string]any{"path": "steps.1.status", "op": "eq", "value": "success"},
	}}
	taskID := seedOrchestrationTask(t, taskRepo, 4, steps)
	t.Cleanup(func() { deleteExecTasks(t, db, taskID) })

	got, err := stepRepo.ListByTaskID(context.Background(), taskID)
	if err != nil || len(got) != 1 {
		t.Fatalf("list: %v %+v", err, got)
	}
	if !got[0].ContinueOnFail || got[0].Attempt != 1 || got[0].Condition["op"] != "eq" {
		t.Fatalf("orchestration fields must round trip: %+v", got[0])
	}
	task, _ := taskRepo.GetByID(context.Background(), taskID)
	if task.MaxParallel != 4 {
		t.Fatalf("max_parallel must round trip, got %d", task.MaxParallel)
	}
}

func TestStepRepository_IntegrationMarkRunningWithCapIsExact(t *testing.T) {
	db := openTestPostgres(t)
	taskRepo, stepRepo := NewTaskRepository(db), NewStepRepository(db)
	taskID := seedOrchestrationTask(t, taskRepo, 2, []domain.Step{{Name: "a"}, {Name: "b"}, {Name: "c"}, {Name: "d"}})
	t.Cleanup(func() { deleteExecTasks(t, db, taskID) })
	ctx := context.Background()
	steps, _ := stepRepo.ListByTaskID(ctx, taskID)

	// 并发争抢 4 个步骤，上限 2：恰好 2 个认领成功——计数+置位在任务行锁内原子。
	results := make(chan bool, len(steps))
	for _, st := range steps {
		go func(id string) {
			ok, err := stepRepo.MarkRunningWithCap(ctx, taskID, domain.StepPhaseForward, id, time.Now(), 2)
			if err != nil {
				t.Errorf("claim: %v", err)
			}
			results <- ok
		}(st.ID)
	}
	granted := 0
	for range steps {
		if <-results {
			granted++
		}
	}
	if granted != 2 {
		t.Fatalf("exactly 2 claims must win under cap 2, got %d", granted)
	}
	// 重复认领同一已 running 步骤必败（CAS 语义保留）。
	running, _ := stepRepo.ListByTaskID(ctx, taskID)
	for _, st := range running {
		if st.Status == domain.StepRunning {
			if ok, _ := stepRepo.MarkRunningWithCap(ctx, taskID, domain.StepPhaseForward, st.ID, time.Now(), 5); ok {
				t.Fatal("an already running step must not be claimable again")
			}
		}
	}
	// 上限 0 退化为纯 CAS。
	for _, st := range running {
		if st.Status == domain.StepPending {
			if ok, err := stepRepo.MarkRunningWithCap(ctx, taskID, domain.StepPhaseForward, st.ID, time.Now(), 0); err != nil || !ok {
				t.Fatalf("cap 0 must fall back to plain CAS: ok=%v err=%v", ok, err)
			}
			break
		}
	}
}

func TestTaskRepository_IntegrationResetStepAndTransition(t *testing.T) {
	db := openTestPostgres(t)
	taskRepo, stepRepo := NewTaskRepository(db), NewStepRepository(db)
	ctx := context.Background()
	taskID := seedOrchestrationTask(t, taskRepo, 0, []domain.Step{{Name: "a"}})
	t.Cleanup(func() { deleteExecTasks(t, db, taskID) })
	steps, _ := stepRepo.ListByTaskID(ctx, taskID)
	step := steps[0]

	now := time.Now().UTC().Truncate(time.Microsecond)
	step.Status, step.ErrorMessage, step.StartedAt, step.FinishedAt = domain.StepFailed, "boom", &now, &now
	step.Output = map[string]any{"exit_code": 1}
	if err := stepRepo.Update(ctx, &step); err != nil {
		t.Fatal(err)
	}
	task, _ := taskRepo.GetByID(ctx, taskID)
	task.Status, task.FinishedAt, task.ErrorMessage, task.ResultSummary = domain.StatusFailed, &now, "boom", "summary"
	if err := taskRepo.Update(ctx, task); err != nil {
		t.Fatal(err)
	}

	reset := domain.ResetStepForRetry(step, now)
	updated, err := taskRepo.ResetStepAndTransition(ctx, taskID, reset, domain.StatusFailed, domain.StatusRunning, func(t *domain.Task) {
		t.FinishedAt, t.ErrorMessage, t.ResultSummary = nil, "", ""
		t.DispatchStatus = domain.DispatchPending
	})
	if err != nil {
		t.Fatalf("reset+transition: %v", err)
	}
	if updated.Status != domain.StatusRunning || updated.FinishedAt != nil || updated.ErrorMessage != "" || updated.ResultSummary != "" {
		t.Fatalf("task must be revived with terminal bookkeeping cleared: %+v", updated)
	}
	after, _ := stepRepo.ListByTaskID(ctx, taskID)
	if after[0].Status != domain.StepPending || after[0].Attempt != 2 || after[0].ErrorMessage != "" ||
		after[0].StartedAt != nil || after[0].FinishedAt != nil || len(after[0].Output) != 0 {
		t.Fatalf("step must be reset for attempt 2: %+v", after[0])
	}

	// 步骤已非 failed（被他人复位）→ CAS 落败，任务状态不得被单独流转。
	_, err = taskRepo.ResetStepAndTransition(ctx, taskID, reset, domain.StatusRunning, domain.StatusRunning, nil)
	if !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("second reset must lose the step CAS, got %v", err)
	}
}

func TestLogStreamRepository_IntegrationOrdersByAttemptThenSequence(t *testing.T) {
	db := openTestPostgres(t)
	taskRepo, logRepo := NewTaskRepository(db), NewLogStreamRepository(db)
	ctx := context.Background()
	taskID := seedOrchestrationTask(t, taskRepo, 0, []domain.Step{{Name: "a"}})
	t.Cleanup(func() { deleteExecTasks(t, db, taskID) })
	stepRepo := NewStepRepository(db)
	steps, _ := stepRepo.ListByTaskID(ctx, taskID)
	now := time.Now().UTC()
	for _, e := range []domain.LogStreamEntry{
		{LogID: uuid.NewString(), LeaseID: "l2", TaskID: taskID, StepID: steps[0].ID, AgentID: "ag", Stream: "stdout", Sequence: 1, Attempt: 2, Content: "second-1", ObservedAt: now},
		{LogID: uuid.NewString(), LeaseID: "l1", TaskID: taskID, StepID: steps[0].ID, AgentID: "ag", Stream: "stdout", Sequence: 2, Attempt: 1, Content: "first-2", ObservedAt: now},
		{LogID: uuid.NewString(), LeaseID: "l1", TaskID: taskID, StepID: steps[0].ID, AgentID: "ag", Stream: "stdout", Sequence: 1, Content: "first-1", ObservedAt: now}, // 历史行形态：未设置轮次视同 1
	} {
		e := e
		if err := logRepo.Create(ctx, &e); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := logRepo.ListByTaskStep(ctx, taskID, steps[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, r := range rows {
		got = append(got, r.Content)
	}
	if strings.Join(got, ",") != "first-1,first-2,second-1" {
		t.Fatalf("logs must order by attempt then sequence, got %v", got)
	}
}
