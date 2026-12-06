package application

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
)

type mutableLogRepo struct {
	mu      sync.Mutex
	entries []domain.LogStreamEntry
}

func (r *mutableLogRepo) Create(_ context.Context, entry *domain.LogStreamEntry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, *entry)
	return nil
}

func (r *mutableLogRepo) ListByTaskStep(_ context.Context, taskID, stepID string) ([]domain.LogStreamEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []domain.LogStreamEntry{}
	for _, e := range r.entries {
		if e.TaskID == taskID && e.StepID == stepID {
			out = append(out, e)
		}
	}
	return out, nil
}

func (r *mutableLogRepo) append(entries ...domain.LogStreamEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, entries...)
}

func streamFixture(t *testing.T) (*DispatchService, *mutableLogRepo, *fakeAgentTaskRepo) {
	t.Helper()
	tasks := &fakeAgentTaskRepo{fakeTaskRepo: newFakeTaskRepo()}
	steps := newFakeStepRepo()
	logs := &mutableLogRepo{}
	svc := NewDispatchService(tasks, steps, newFakeLeaseRepo(), logs, &fakeSpecReader{}, &fakeMediumLister{}, NoopAuditRecorder{}, 300)
	now := time.Now()
	_ = tasks.Create(context.Background(), &domain.Task{
		ID: "task-s1", Name: "流式任务", RiskLevel: domain.RiskLow,
		Status: domain.StatusRunning, CreatedAt: now, UpdatedAt: now,
	})
	return svc, logs, tasks
}

func TestStreamLogsEmitsThenTerminatesOnSuccess(t *testing.T) {
	svc, logs, tasks := streamFixture(t)
	logs.append(domain.LogStreamEntry{
		LogID: "log-1", TaskID: "task-s1", StepID: "step-1", Sequence: 0,
		Stream: "stdout", Content: "first", ObservedAt: time.Now(),
	})

	got := []LogEntryDTO{}
	done := make(chan error, 1)
	go func() {
		done <- svc.StreamLogs(context.Background(), "task-s1", "step-1", func(e LogEntryDTO) error {
			got = append(got, e)
			return nil
		})
	}()

	// 让第一轮游标建立后追加新行，再翻终态——验证增量推送。
	time.Sleep(1200 * time.Millisecond)
	logs.append(domain.LogStreamEntry{
		LogID: "log-2", TaskID: "task-s1", StepID: "step-1", Sequence: 1,
		Stream: "stdout", Content: "second", ObservedAt: time.Now(),
	})
	task, err := tasks.GetByID(context.Background(), "task-s1")
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	task.Status = domain.StatusSuccess
	if err := tasks.Update(context.Background(), task); err != nil {
		t.Fatalf("update task: %v", err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("stream error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not terminate after task success")
	}
	if len(got) != 2 {
		t.Fatalf("emitted %d entries, want 2: %+v", len(got), got)
	}
	if got[0].Content != "first" || got[1].Content != "second" {
		t.Fatalf("order/content wrong: %+v", got)
	}
	if got[1].Sequence <= got[0].Sequence {
		t.Fatalf("sequence not monotonic: %+v", got)
	}
}

func TestStreamLogsContextCancelExits(t *testing.T) {
	svc, _, _ := streamFixture(t) // 任务保持 running——永不终态
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- svc.StreamLogs(ctx, "task-s1", "step-1", func(LogEntryDTO) error { return nil })
	}()
	time.Sleep(1200 * time.Millisecond) // 至少完成一轮轮询
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("cancel exit must be nil error, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stream did not exit on context cancel")
	}
}

func TestStreamLogsTerminalBeforeStartDrainsOnce(t *testing.T) {
	svc, logs, tasks := streamFixture(t)
	logs.append(domain.LogStreamEntry{
		LogID: "log-1", TaskID: "task-s1", StepID: "step-1", Sequence: 0,
		Stream: "stdout", Content: "only", ObservedAt: time.Now(),
	})
	// 任务已终态：首轮即排空返回，不挂起。
	task, _ := tasks.GetByID(context.Background(), "task-s1")
	task.Status = domain.StatusFailed
	_ = tasks.Update(context.Background(), task)

	got := 0
	done := make(chan error, 1)
	go func() {
		done <- svc.StreamLogs(context.Background(), "task-s1", "step-1", func(LogEntryDTO) error {
			got++
			return nil
		})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("stream error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("terminal task stream must drain and close immediately")
	}
	if got != 1 {
		t.Fatalf("emitted %d, want 1", got)
	}
}
