package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
)

type captureAuditRecorder struct {
	records []AuditRecord
}

func (r *captureAuditRecorder) Record(_ context.Context, rec AuditRecord) error {
	r.records = append(r.records, rec)
	return nil
}

func lifecycleFixture() (*AgentLifecycleWorker, *fakeAgentRepo, *fakeLeaseRepo, *fakeTaskRepo, *fakeStepRepo, *captureAuditRecorder) {
	agents := newFakeAgentRepo()
	leases := newFakeLeaseRepo()
	tasks := newFakeTaskRepo()
	steps := newFakeStepRepo()
	audit := &captureAuditRecorder{}
	w := NewAgentLifecycleWorker(agents, leases, tasks, steps, audit, 180*time.Second, 60*time.Second)
	w.now = func() time.Time { return time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC) }
	return w, agents, leases, tasks, steps, audit
}

func TestLifecycleOfflineStaleAgent(t *testing.T) {
	w, agents, _, _, _, audit := lifecycleFixture()
	stale := time.Date(2026, 12, 5, 14, 50, 0, 0, time.UTC) // 10 分钟前 > 180s 阈值
	fresh := time.Date(2026, 12, 5, 14, 59, 30, 0, time.UTC)
	agents.byID["agent-stale"] = &domain.ExecutionAgent{
		AgentID: "agent-stale", MediumID: "med-1", Status: domain.AgentOnline, LastHeartbeat: &stale,
	}
	agents.byID["agent-fresh"] = &domain.ExecutionAgent{
		AgentID: "agent-fresh", MediumID: "med-1", Status: domain.AgentOnline, LastHeartbeat: &fresh,
	}

	if err := w.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if agents.byID["agent-stale"].Status != domain.AgentOffline {
		t.Fatalf("stale agent must go offline, got %s", agents.byID["agent-stale"].Status)
	}
	if agents.byID["agent-fresh"].Status != domain.AgentOnline {
		t.Fatalf("fresh agent must stay online, got %s", agents.byID["agent-fresh"].Status)
	}
	found := false
	for _, rec := range audit.records {
		if rec.Action == "agent_offline" && rec.ResourceID == "agent-stale" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected agent_offline audit, got %+v", audit.records)
	}
}

func TestLifecycleReapExpiredLeaseRedispatches(t *testing.T) {
	w, agents, leases, tasks, steps, audit := lifecycleFixture()
	now := w.now()
	// 编排中任务：running/leased，step-1 running，过期 active 租约。
	_ = tasks.Create(context.Background(), &domain.Task{
		ID: "task-1", Name: "t", Status: domain.StatusRunning, ExecutionMode: domain.ModeAgent,
		MediumID: "med-1", DispatchStatus: domain.DispatchLeased, LeaseID: "lease-1", AgentID: "agent-1",
		CreatedAt: now, UpdatedAt: now,
	})
	_ = steps.Create(context.Background(), &domain.Step{
		ID: "step-1", TaskID: "task-1", StepOrder: 1, Status: domain.StepRunning,
		StartedAt: &now, CreatedAt: now, UpdatedAt: now,
	})
	_ = leases.Create(context.Background(), &domain.ExecutionLease{
		LeaseID: "lease-1", TaskID: "task-1", StepID: "step-1", AgentID: "agent-1", MediumID: "med-1",
		Status: domain.LeaseActive, ExpiresAt: now.Add(-time.Minute), CreatedAt: now, UpdatedAt: now,
	})
	agents.byID["agent-1"] = &domain.ExecutionAgent{
		AgentID: "agent-1", MediumID: "med-1", Status: domain.AgentOnline,
		RunningTasks: 1, FreeSlots: 0, LastHeartbeat: &now,
	}

	if err := w.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if leases.byID["lease-1"].Status != domain.LeaseReleased {
		t.Fatalf("lease must be released, got %s", leases.byID["lease-1"].Status)
	}
	stepRows, _ := steps.ListByTaskID(context.Background(), "task-1")
	if len(stepRows) != 1 || stepRows[0].Status != domain.StepPending {
		t.Fatalf("step must return to pending, got %+v", stepRows)
	}
	if stepRows[0].StartedAt != nil {
		t.Fatal("step started_at must be cleared")
	}
	task := tasks.byID["task-1"]
	if task.DispatchStatus != domain.DispatchPending {
		t.Fatalf("task must return to dispatch pending, got %s", task.DispatchStatus)
	}
	if task.LeaseID != "" || task.AgentID != "" {
		t.Fatalf("lease binding must be cleared, got lease=%q agent=%q", task.LeaseID, task.AgentID)
	}
	if agents.byID["agent-1"].RunningTasks != 0 || agents.byID["agent-1"].FreeSlots != 1 {
		t.Fatalf("slots must be reclaimed, got running=%d free=%d",
			agents.byID["agent-1"].RunningTasks, agents.byID["agent-1"].FreeSlots)
	}
	foundReap := false
	for _, rec := range audit.records {
		if rec.Action == "lease_expired" {
			foundReap = true
		}
	}
	if !foundReap {
		t.Fatalf("expected lease_expired audit, got %+v", audit.records)
	}
}

func TestLifecycleReapTerminalTaskCleanupOnly(t *testing.T) {
	w, _, leases, tasks, steps, audit := lifecycleFixture()
	now := w.now()
	_ = tasks.Create(context.Background(), &domain.Task{
		ID: "task-t", Name: "t", Status: domain.StatusSuccess, ExecutionMode: domain.ModeAgent,
		MediumID: "med-1", DispatchStatus: domain.DispatchDispatched, CreatedAt: now, UpdatedAt: now,
	})
	_ = steps.Create(context.Background(), &domain.Step{
		ID: "step-t", TaskID: "task-t", StepOrder: 1, Status: domain.StepSuccess, CreatedAt: now, UpdatedAt: now,
	})
	_ = leases.Create(context.Background(), &domain.ExecutionLease{
		LeaseID: "lease-t", TaskID: "task-t", StepID: "step-t", AgentID: "agent-x", MediumID: "med-1",
		Status: domain.LeaseActive, ExpiresAt: now.Add(-time.Minute), CreatedAt: now, UpdatedAt: now,
	})

	if err := w.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if leases.byID["lease-t"].Status != domain.LeaseReleased {
		t.Fatal("terminal task lease must still be released")
	}
	if tasks.byID["task-t"].Status != domain.StatusSuccess {
		t.Fatal("terminal task status must not change")
	}
	stepRows, _ := steps.ListByTaskID(context.Background(), "task-t")
	if stepRows[0].Status != domain.StepSuccess {
		t.Fatal("terminal step must not be reset")
	}
	for _, rec := range audit.records {
		if rec.Action == "lease_expired" {
			if cleanup, _ := rec.Payload["cleanup_only"].(bool); !cleanup {
				t.Fatalf("terminal reap must be cleanup_only, got %+v", rec.Payload)
			}
			return
		}
	}
	t.Fatal("expected lease_expired audit")
}

func TestLifecycleSkipsUnexpiredLease(t *testing.T) {
	w, _, leases, tasks, steps, _ := lifecycleFixture()
	now := w.now()
	_ = tasks.Create(context.Background(), &domain.Task{
		ID: "task-ok", Name: "t", Status: domain.StatusRunning, ExecutionMode: domain.ModeAgent,
		MediumID: "med-1", DispatchStatus: domain.DispatchLeased, CreatedAt: now, UpdatedAt: now,
	})
	_ = steps.Create(context.Background(), &domain.Step{
		ID: "step-ok", TaskID: "task-ok", StepOrder: 1, Status: domain.StepRunning, CreatedAt: now, UpdatedAt: now,
	})
	_ = leases.Create(context.Background(), &domain.ExecutionLease{
		LeaseID: "lease-ok", TaskID: "task-ok", StepID: "step-ok", AgentID: "agent-1", MediumID: "med-1",
		Status: domain.LeaseActive, ExpiresAt: now.Add(5 * time.Minute), CreatedAt: now, UpdatedAt: now,
	})
	if err := w.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if leases.byID["lease-ok"].Status != domain.LeaseActive {
		t.Fatal("unexpired lease must stay active")
	}
	stepRows, _ := steps.ListByTaskID(context.Background(), "task-ok")
	if stepRows[0].Status != domain.StepRunning {
		t.Fatal("running step must not be touched")
	}
}

// 批次 J3 对称竞态加固：扫描-更新窗口内被续期的租约不得被回收覆盖（契约 §7.2）。
// 模拟：扫描快照过期，但 reap 前 agent 已续期（expires_at 推进到未来）。
func TestLifecycleReapSkipsLeaseRenewedAfterScan(t *testing.T) {
	w, agents, leases, tasks, steps, audit := lifecycleFixture()
	now := w.now()
	_ = tasks.Create(context.Background(), &domain.Task{
		ID: "task-1", Name: "t", Status: domain.StatusRunning, ExecutionMode: domain.ModeAgent,
		MediumID: "med-1", DispatchStatus: domain.DispatchLeased, LeaseID: "lease-1", AgentID: "agent-1",
		CreatedAt: now, UpdatedAt: now,
	})
	_ = steps.Create(context.Background(), &domain.Step{
		ID: "step-1", TaskID: "task-1", StepOrder: 1, Status: domain.StepRunning,
		StartedAt: &now, CreatedAt: now, UpdatedAt: now,
	})
	// 租约在扫描口径已过期（ListExpiredActive 命中），但此处直接调 reapOneLease 模拟
	// 扫描快照后的处理；在此之前租约已被续期到未来。
	renewedExpiry := now.Add(10 * time.Minute)
	_ = leases.Create(context.Background(), &domain.ExecutionLease{
		LeaseID: "lease-1", TaskID: "task-1", StepID: "step-1", AgentID: "agent-1", MediumID: "med-1",
		Status: domain.LeaseActive, ExpiresAt: renewedExpiry, CreatedAt: now, UpdatedAt: now,
	})
	agents.byID["agent-1"] = &domain.ExecutionAgent{
		AgentID: "agent-1", MediumID: "med-1", Status: domain.AgentOnline,
		RunningTasks: 1, FreeSlots: 0, LastHeartbeat: &now,
	}

	lease := leases.byID["lease-1"]
	snapshot := *lease // 扫描快照（过期视角）；reap 时仓内已是续期后状态
	snapshot.ExpiresAt = now.Add(-time.Minute)
	if err := w.reapOneLease(context.Background(), &snapshot, now); err != nil {
		t.Fatal(err)
	}
	// 关键不变式：续期后的租约不被覆盖——状态仍 active、expires_at 保持续期值。
	stored := leases.byID["lease-1"]
	if stored.Status != domain.LeaseActive {
		t.Fatalf("renewed lease must stay active, got %s", stored.Status)
	}
	if !stored.ExpiresAt.Equal(renewedExpiry) {
		t.Fatalf("renewed expiry overwritten: %v", stored.ExpiresAt)
	}
	// 步骤/任务/槽位不做任何复位。
	stepRows, _ := steps.ListByTaskID(context.Background(), "task-1")
	if len(stepRows) != 1 || stepRows[0].Status != domain.StepRunning {
		t.Fatalf("step must stay running, got %+v", stepRows)
	}
	if tasks.byID["task-1"].DispatchStatus != domain.DispatchLeased {
		t.Fatal("task dispatch must stay leased")
	}
	for _, rec := range audit.records {
		if rec.Action == "lease_expired" {
			t.Fatalf("no lease_expired audit expected for skipped reap, got %+v", audit.records)
		}
	}
}
