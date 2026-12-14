package application

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/execution/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

// 批次 J3 续租用例测试（契约 §7.2）。复用 orchestrationFixture 的 fake 仓与固定时钟。

func renewFixture() (*DispatchService, *fakeAgentTaskRepo, *fakeStepRepo, *domain.ExecutionAgent, *captureAuditRecorder) {
	svc, tasks, steps, agent := orchestrationFixture()
	audit := &captureAuditRecorder{}
	svc.audit = audit
	return svc, tasks, steps, agent, audit
}

func leaseForRenew(t *testing.T, svc *DispatchService, agent *domain.ExecutionAgent) *LeaseTaskResult {
	t.Helper()
	leased, err := svc.Lease(context.Background(), agent)
	if err != nil {
		t.Fatal(err)
	}
	if leased.TaskID == "" {
		t.Fatal("expected a leasable step")
	}
	if leased.ExpiresAt == 0 || leased.LeaseTTLSeconds != 300 {
		t.Fatalf("lease response missing expires_at/lease_ttl_seconds: %+v", leased)
	}
	return leased
}

func TestRenewLeaseSuccessExtendsExpiry(t *testing.T) {
	svc, tasks, steps, agent, audit := renewFixture()
	seedOrchestrationTask(tasks, steps)
	leased := leaseForRenew(t, svc, agent)

	// 时钟推进 100 秒后续租：new expires = now+TTL，晚于原 expires_at。
	base := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return base.Add(100 * time.Second) }
	out, err := svc.RenewLease(context.Background(), agent, leased.TaskID, RenewLeaseInput{
		LeaseID: leased.LeaseID, StepID: leased.StepID,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := base.Add(100*time.Second + 300*time.Second).Unix()
	if out.ExpiresAt != want {
		t.Fatalf("expires_at=%d want %d", out.ExpiresAt, want)
	}
	if out.LeaseTTLSeconds != 300 || out.LeaseID != leased.LeaseID {
		t.Fatalf("unexpected response %+v", out)
	}
	// 仓储层确已推进。
	stored, err := svc.leases.GetByID(context.Background(), leased.LeaseID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ExpiresAt.Unix() != want {
		t.Fatalf("stored expires_at=%d want %d", stored.ExpiresAt.Unix(), want)
	}
	// 审计 lease_renewed 已写。
	found := false
	for _, rec := range audit.records {
		if rec.Action == AuditLeaseRenewed {
			found = true
			if rec.Payload["lease_id"] != leased.LeaseID || rec.Payload["agent_id"] != agent.AgentID {
				t.Fatalf("audit payload mismatch %+v", rec.Payload)
			}
		}
	}
	if !found {
		t.Fatalf("expected lease_renewed audit, got %+v", audit.records)
	}
}

func TestRenewLeaseWrongAgentDenied(t *testing.T) {
	svc, tasks, steps, agent, _ := renewFixture()
	seedOrchestrationTask(tasks, steps)
	leased := leaseForRenew(t, svc, agent)

	other := &domain.ExecutionAgent{AgentID: "agent-evil", MediumID: "med-1", Status: domain.AgentOnline, FreeSlots: 1}
	_, err := svc.RenewLease(context.Background(), other, leased.TaskID, RenewLeaseInput{
		LeaseID: leased.LeaseID, StepID: leased.StepID,
	})
	if apperr.CodeOf(err) != apperr.CodePermissionDenied {
		t.Fatalf("want PERMISSION_DENIED, got %v", err)
	}
}

func TestRenewLeaseExpiredRejected(t *testing.T) {
	svc, tasks, steps, agent, _ := renewFixture()
	seedOrchestrationTask(tasks, steps)
	leased := leaseForRenew(t, svc, agent)

	// 时钟推进超过 TTL：租约已过期，validateLease 同口径拒绝。
	base := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return base.Add(301 * time.Second) }
	_, err := svc.RenewLease(context.Background(), agent, leased.TaskID, RenewLeaseInput{
		LeaseID: leased.LeaseID, StepID: leased.StepID,
	})
	if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("want FAILED_PRECONDITION, got %v", err)
	}
}

func TestRenewLeaseMaxLifetimeReached(t *testing.T) {
	svc, tasks, steps, agent, _ := renewFixture()
	svc.SetLeaseMaxLifetime(200 * time.Second)
	seedOrchestrationTask(tasks, steps)
	leased := leaseForRenew(t, svc, agent)

	// created_at=base；max lifetime 200s；now=base+201s 已超过上限——拒绝。
	base := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return base.Add(201 * time.Second) }
	_, err := svc.RenewLease(context.Background(), agent, leased.TaskID, RenewLeaseInput{
		LeaseID: leased.LeaseID, StepID: leased.StepID,
	})
	if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("want FAILED_PRECONDITION, got %v", err)
	}
	if err != nil && !strings.Contains(err.Error(), "max lifetime") {
		t.Fatalf("expected max lifetime message, got %v", err)
	}
}

func TestRenewLeasePartialCapTruncation(t *testing.T) {
	svc, tasks, steps, agent, _ := renewFixture()
	svc.SetLeaseMaxLifetime(350 * time.Second)
	seedOrchestrationTask(tasks, steps)
	leased := leaseForRenew(t, svc, agent)

	// now=base+100s：now+TTL=base+400s 超过上限 base+350s——截断到上限点（部分续期）。
	base := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return base.Add(100 * time.Second) }
	out, err := svc.RenewLease(context.Background(), agent, leased.TaskID, RenewLeaseInput{
		LeaseID: leased.LeaseID, StepID: leased.StepID,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := base.Add(350 * time.Second).Unix()
	if out.ExpiresAt != want {
		t.Fatalf("expires_at=%d want capped %d", out.ExpiresAt, want)
	}
}

// racyLeaseRepo 在 RenewActive 前回调——模拟生命周期 worker 在校验与续期间的回收竞态。
type racyLeaseRepo struct {
	*fakeLeaseRepo
	beforeRenew func()
}

func (r *racyLeaseRepo) RenewActive(ctx context.Context, leaseID string, newExpiresAt, now time.Time) (bool, error) {
	if r.beforeRenew != nil {
		r.beforeRenew()
	}
	return r.fakeLeaseRepo.RenewActive(ctx, leaseID, newExpiresAt, now)
}

func TestRenewLeaseRaceWithReaperRejected(t *testing.T) {
	svc, tasks, steps, agent, _ := renewFixture()
	seedOrchestrationTask(tasks, steps)
	// 换装竞态 fake：续期瞬间租约被 worker 回收（status=released）。
	base := newFakeLeaseRepo()
	svc.leases = &racyLeaseRepo{fakeLeaseRepo: base}
	// 注意：claimStepForAgent 走的 leases.Create 也经此仓——提前换装不影响创建路径。
	leased := leaseForRenew(t, svc, agent)

	svc.leases.(*racyLeaseRepo).beforeRenew = func() {
		if l, err := base.GetByID(context.Background(), leased.LeaseID); err == nil {
			l.Status = domain.LeaseReleased
			now := time.Now()
			l.ReleasedAt = &now
			_ = base.Update(context.Background(), l)
		}
	}
	later := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC).Add(100 * time.Second)
	svc.now = func() time.Time { return later }
	_, err := svc.RenewLease(context.Background(), agent, leased.TaskID, RenewLeaseInput{
		LeaseID: leased.LeaseID, StepID: leased.StepID,
	})
	if apperr.CodeOf(err) != apperr.CodeFailedPrecondition {
		t.Fatalf("want FAILED_PRECONDITION on reclaimed lease, got %v", err)
	}
	// 关键不变式：被回收租约绝不能复活——仓储状态仍为 released。
	stored, gerr := base.GetByID(context.Background(), leased.LeaseID)
	if gerr != nil {
		t.Fatal(gerr)
	}
	if stored.Status != domain.LeaseReleased {
		t.Fatalf("reclaimed lease resurrected: status=%s", stored.Status)
	}
}
