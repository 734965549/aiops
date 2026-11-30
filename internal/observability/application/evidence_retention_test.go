package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/observability/domain"
)

type fakeEvidenceRetentionRepo struct {
	bytes   int64
	expired []domain.EvidencePayloadCandidate
	oldest  []domain.EvidencePayloadCandidate
	purged  []string
	reasons []string
}

func (f *fakeEvidenceRetentionRepo) PayloadBytes(context.Context) (int64, error) { return f.bytes, nil }
func (f *fakeEvidenceRetentionRepo) ListExpiredPayloads(context.Context, time.Time, int) ([]domain.EvidencePayloadCandidate, error) {
	return f.expired, nil
}
func (f *fakeEvidenceRetentionRepo) ListOldestPayloads(context.Context, int) ([]domain.EvidencePayloadCandidate, error) {
	out := make([]domain.EvidencePayloadCandidate, 0, len(f.oldest))
	for _, candidate := range f.oldest {
		purged := false
		for _, id := range f.purged {
			if id == candidate.EvidenceID {
				purged = true
				break
			}
		}
		if !purged {
			out = append(out, candidate)
		}
	}
	return out, nil
}
func (f *fakeEvidenceRetentionRepo) PurgePayloads(_ context.Context, ids []string, reason string, _ time.Time) (int, error) {
	f.purged = append(f.purged, ids...)
	f.reasons = append(f.reasons, reason)
	for _, id := range ids {
		for _, candidate := range f.oldest {
			if candidate.EvidenceID == id {
				f.bytes -= candidate.Bytes
			}
		}
	}
	return len(ids), nil
}

func TestEvidenceRetentionRunOncePurgesExpiredAndOldestOverBudget(t *testing.T) {
	repo := &fakeEvidenceRetentionRepo{
		bytes:   300,
		expired: []domain.EvidencePayloadCandidate{{EvidenceID: "ev-old", Bytes: 10}},
		oldest:  []domain.EvidencePayloadCandidate{{EvidenceID: "ev-1", Bytes: 120}, {EvidenceID: "ev-2", Bytes: 100}, {EvidenceID: "ev-3", Bytes: 80}},
	}
	svc := NewEvidenceRetentionService(repo, NoopAuditRecorder{}, EvidenceRetentionPolicy{
		Retention: 24 * time.Hour, BudgetBytes: 200, BatchSize: 10,
	})
	stats := svc.RunOnce(context.Background())
	if stats.ExpiredPurged != 1 || stats.BudgetPurged != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	if len(repo.purged) != 2 || repo.purged[0] != "ev-old" || repo.purged[1] != "ev-1" {
		t.Fatalf("purged = %+v", repo.purged)
	}
	if repo.reasons[0] != EvidencePurgeReasonRetentionExpired || repo.reasons[1] != EvidencePurgeReasonStorageBudget {
		t.Fatalf("reasons = %+v", repo.reasons)
	}
}

func TestEvidenceRetentionSkipsPayloadWithinBudget(t *testing.T) {
	repo := &fakeEvidenceRetentionRepo{bytes: 100}
	svc := NewEvidenceRetentionService(repo, NoopAuditRecorder{}, EvidenceRetentionPolicy{
		Retention: 24 * time.Hour, BudgetBytes: 200,
	})
	stats := svc.RunOnce(context.Background())
	if stats.ExpiredPurged != 0 || stats.BudgetPurged != 0 || len(repo.purged) != 0 {
		t.Fatalf("unexpected purge stats=%+v purged=%+v", stats, repo.purged)
	}
}
