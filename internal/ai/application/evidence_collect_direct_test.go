package application

import (
	"context"
	"testing"
	"time"

	aievidence "github.com/734965549/aiops/internal/ai/evidence"
)

// evidence_collect_direct_test.go 告警触发链直连采集集成测试（P2-2）：
// 入队独立于 activity 作业、执行链定稿落库、功能关闭无作业、频率闸门语义。

func newDirectCollectService(repo *fakeCollectJobRepo, direct *PostgresDirectCollectService) (*EvidenceCollectService, *fakeEvidenceLinkPort, *fakePostgresEvidenceStore) {
	links := &fakeEvidenceLinkPort{}
	store := &fakePostgresEvidenceStore{}
	svc := NewEvidenceCollectService(repo, &fakePostgresEvidencePort{}, store, links, 0, 15*time.Minute)
	if direct != nil {
		svc.SetPostgresDirectCollector(direct)
	}
	return svc, links, store
}

func okDirectCollectService() *PostgresDirectCollectService {
	creds := &fakeDirectCredentialPort{
		credential: &DBDirectConnCredential{CredentialID: "cred-1", Host: "h", Port: 5432, DBName: "d", Username: "u", Password: "p"},
		gateAllow:  true,
	}
	templates := &fakeDirectTemplatesPort{outcome: &PostgresDirectTemplateOutcome{
		HeldLocks: []aievidence.HeldLockRow{{PID: 42, UserHash: "u:abc", LockType: "relation", LockMode: "AccessShareLock"}},
		Executed:  []string{"held_locks.v1", "xact_xid.v1"},
	}}
	return NewPostgresDirectCollectService(creds, templates, time.Minute)
}

func TestDirectEnqueueParallelToPostgresJob(t *testing.T) {
	repo := newFakeCollectJobRepo()
	svc, _, _ := newDirectCollectService(repo, okDirectCollectService())
	if !svc.EnqueueAlertTrigger(context.Background(), collectTestAlert()) {
		t.Fatal("expected enqueue")
	}
	// 同一告警触发应入队两个作业：activity 采集 + 直连采集。
	collectors := map[string]int{}
	for _, job := range repo.jobs {
		collectors[job.Collector]++
	}
	if collectors[EvidenceCollectCollectorPostgresV2] != 1 || collectors[EvidenceCollectCollectorPostgresDirectV1] != 1 {
		t.Fatalf("expected postgres+direct jobs, got %v", collectors)
	}
}

func TestDirectEnqueueAbsentWhenFeatureDisabled(t *testing.T) {
	repo := newFakeCollectJobRepo()
	// 未注入直连编排（功能关闭）：只入队 activity 作业。
	svc, _, _ := newDirectCollectService(repo, nil)
	svc.EnqueueAlertTrigger(context.Background(), collectTestAlert())
	for _, job := range repo.jobs {
		if job.Collector == EvidenceCollectCollectorPostgresDirectV1 {
			t.Fatalf("direct job must not exist when feature disabled")
		}
	}
}

func TestDirectExecutePersistsEvidenceAndLinks(t *testing.T) {
	repo := newFakeCollectJobRepo()
	svc, links, store := newDirectCollectService(repo, okDirectCollectService())
	svc.EnqueueAlertTrigger(context.Background(), collectTestAlert())
	executed := svc.RunOnce(context.Background(), 10)
	if executed != 2 {
		t.Fatalf("expected 2 executed jobs, got %d", executed)
	}
	if store.heldLocksCalls != 1 {
		t.Fatalf("held locks evidence must be persisted once, got %d", store.heldLocksCalls)
	}
	if store.savedHeldLocks == nil || store.savedHeldLocks.EvidenceID == "" {
		t.Fatalf("persisted evidence must carry evidence id")
	}
	// 证据必须关联到告警（context 关系）。
	foundLink := false
	for _, call := range links.calls {
		if call[0] == store.savedHeldLocks.EvidenceID && call[1] == EvidenceSubjectAlert {
			foundLink = true
		}
	}
	if !foundLink {
		t.Fatalf("direct evidence must be linked to alert: %+v", links.calls)
	}
	// 作业终态 done 且带 evidence_id。
	for _, job := range repo.jobs {
		if job.Collector == EvidenceCollectCollectorPostgresDirectV1 {
			if job.Status != EvidenceCollectStatusDone {
				t.Fatalf("direct job status = %q, want done", job.Status)
			}
			if job.EvidenceID == "" {
				t.Fatalf("direct job must record evidence id")
			}
		}
	}
}

func TestDirectExecuteNoCredentialSkipsWithoutError(t *testing.T) {
	repo := newFakeCollectJobRepo()
	creds := &fakeDirectCredentialPort{credential: nil} // 未登记凭据
	direct := NewPostgresDirectCollectService(creds, &fakeDirectTemplatesPort{}, time.Minute)
	svc, _, store := newDirectCollectService(repo, direct)
	svc.EnqueueAlertTrigger(context.Background(), collectTestAlert())
	svc.RunOnce(context.Background(), 10)
	// 未登记凭据是 skipped 业务结果而非错误：作业仍 done，无证据落库。
	for _, job := range repo.jobs {
		if job.Collector == EvidenceCollectCollectorPostgresDirectV1 {
			if job.Status != EvidenceCollectStatusDone {
				t.Fatalf("no-credential direct job must finish done, got %q", job.Status)
			}
			if job.EvidenceID != "" {
				t.Fatalf("skipped direct collect must not carry evidence id")
			}
		}
	}
	if store.heldLocksCalls != 0 {
		t.Fatalf("non-ok evidence must not be persisted")
	}
}

func TestDirectFrequencyGateSharesCredentialNotAlert(t *testing.T) {
	// 频率闸门是按凭据（实例）的 TryMarkCollected，独立于告警级冷却——
	// 同实例不同告警共享同一直连频率预算。
	creds := &fakeDirectCredentialPort{
		credential: &DBDirectConnCredential{CredentialID: "cred-1"},
		gateAllow:  false, // 频率受限
	}
	templates := &fakeDirectTemplatesPort{}
	direct := NewPostgresDirectCollectService(creds, templates, time.Minute)
	repo := newFakeCollectJobRepo()
	svc, _, _ := newDirectCollectService(repo, direct)
	svc.EnqueueAlertTrigger(context.Background(), collectTestAlert())
	svc.RunOnce(context.Background(), 10)
	if templates.callCount != 0 {
		t.Fatalf("frequency-limited direct collect must not connect to database")
	}
	for _, job := range repo.jobs {
		if job.Collector == EvidenceCollectCollectorPostgresDirectV1 && job.EvidenceID != "" {
			t.Fatalf("frequency-limited collect must not produce evidence")
		}
	}
}
