package application

// 批次 W9b 候选 decay/expiry worker 测试。

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

func seedCandidate(t *testing.T, svc *DependencyCandidateService, repo *fakeDependencyCandidateRepo, appName string) {
	t.Helper()
	if _, err := svc.RecordPostgresEvidence(context.Background(), negativeInput(appName)); err != nil {
		t.Fatalf("seed candidate: %v", err)
	}
}

func TestExpiryWorkerExpiresStaleProposed(t *testing.T) {
	svc, candidates, _ := dependencyCandidateFixture()
	seedCandidate(t, svc, candidates, "payment-api")
	if len(candidates.rows) != 1 {
		t.Fatalf("expected seeded candidate, got %d", len(candidates.rows))
	}
	// 人工老化：last_seen 40 天前。
	candidates.rows[0].LastSeenAt = time.Now().UTC().Add(-40 * 24 * time.Hour)
	worker := NewCandidateExpiryWorker(candidates, NoopAuditRecorder{}, 30)
	expired, err := worker.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if expired != 1 {
		t.Fatalf("expected 1 expired, got %d", expired)
	}
	if candidates.rows[0].Status != domain.DependencyCandidateStatusExpired {
		t.Fatalf("status should be expired, got %q", candidates.rows[0].Status)
	}
}

func TestExpiryWorkerSkipsFreshProposed(t *testing.T) {
	svc, candidates, _ := dependencyCandidateFixture()
	seedCandidate(t, svc, candidates, "payment-api")
	candidates.rows[0].LastSeenAt = time.Now().UTC().Add(-2 * time.Hour) // 2 小时前——新鲜
	worker := NewCandidateExpiryWorker(candidates, NoopAuditRecorder{}, 30)
	expired, err := worker.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if expired != 0 {
		t.Fatalf("fresh candidate must not expire, got %d", expired)
	}
	if candidates.rows[0].Status != domain.DependencyCandidateStatusProposed {
		t.Fatalf("status should stay proposed, got %q", candidates.rows[0].Status)
	}
}

func TestExpiryWorkerSkipsConfirmedAndRejected(t *testing.T) {
	_, candidates, _ := dependencyCandidateFixture()
	stale := time.Now().UTC().Add(-60 * 24 * time.Hour)
	for _, status := range []string{domain.DependencyCandidateStatusConfirmed, domain.DependencyCandidateStatusRejected} {
		candidates.rows = append(candidates.rows, domain.DependencyCandidate{
			ID: "c-" + status, Status: status, LastSeenAt: stale,
			RelationType: domain.RelationDependsOn,
		})
	}
	worker := NewCandidateExpiryWorker(candidates, NoopAuditRecorder{}, 30)
	expired, err := worker.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if expired != 0 {
		t.Fatalf("decision-status candidates must never decay, got %d", expired)
	}
}

func TestExpiryWorkerDisabledWhenDaysZero(t *testing.T) {
	_, candidates, _ := dependencyCandidateFixture()
	worker := NewCandidateExpiryWorker(candidates, NoopAuditRecorder{}, 0)
	expired, err := worker.RunOnce(context.Background())
	if err != nil || expired != 0 {
		t.Fatalf("days=0 should no-op, got expired=%d err=%v", expired, err)
	}
}

func TestExpiryWorkerWritesSummaryAudit(t *testing.T) {
	svc, candidates, _ := dependencyCandidateFixture()
	seedCandidate(t, svc, candidates, "payment-api")
	candidates.rows[0].LastSeenAt = time.Now().UTC().Add(-40 * 24 * time.Hour)
	audit := &captureAssetAudit{}
	worker := NewCandidateExpiryWorker(candidates, audit, 30)
	if _, err := worker.RunOnce(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(audit.rows) != 1 {
		t.Fatalf("expected 1 summary audit, got %d", len(audit.rows))
	}
	rec := audit.rows[0]
	if rec.Action != AuditExpireDependencyCandidate {
		t.Fatalf("audit action should be expire, got %q", rec.Action)
	}
	if count, ok := rec.Payload["expired_count"].(int); !ok || count != 1 {
		t.Fatalf("audit payload should carry count, got %+v", rec.Payload)
	}
}

func TestExpiryWorkerNoAuditWhenNothingExpired(t *testing.T) {
	_, candidates, _ := dependencyCandidateFixture()
	audit := &captureAssetAudit{}
	worker := NewCandidateExpiryWorker(candidates, audit, 30)
	if _, err := worker.RunOnce(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(audit.rows) != 0 {
		t.Fatalf("empty round must not write audit noise, got %d", len(audit.rows))
	}
}

func TestExpiredCandidateRevivesOnNewObservation(t *testing.T) {
	svc, candidates, _ := dependencyCandidateFixture()
	seedCandidate(t, svc, candidates, "payment-api")
	if len(candidates.rows) != 1 {
		t.Fatalf("expected candidate, got %d", len(candidates.rows))
	}
	// 手动置 expired 模拟衰减后状态。
	candidates.rows[0].Status = domain.DependencyCandidateStatusExpired
	// 新观测到达——upsert 路径应复活为 proposed。
	if _, err := svc.RecordPostgresEvidence(context.Background(), negativeInput("payment-api")); err != nil {
		t.Fatalf("observation: %v", err)
	}
	if candidates.rows[0].Status != domain.DependencyCandidateStatusProposed {
		t.Fatalf("expired candidate should revive to proposed on new observation, got %q", candidates.rows[0].Status)
	}
}

func TestRejectedCandidateNeverRevives(t *testing.T) {
	svc, candidates, _ := dependencyCandidateFixture()
	seedCandidate(t, svc, candidates, "payment-api")
	candidates.rows[0].Status = domain.DependencyCandidateStatusRejected
	if _, err := svc.RecordPostgresEvidence(context.Background(), negativeInput("payment-api")); err != nil {
		t.Fatalf("observation: %v", err)
	}
	if candidates.rows[0].Status != domain.DependencyCandidateStatusRejected {
		t.Fatalf("rejected is a human decision and must never auto-revive, got %q", candidates.rows[0].Status)
	}
}
