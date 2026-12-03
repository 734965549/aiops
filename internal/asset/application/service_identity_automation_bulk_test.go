package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/asset/domain"
)

type perBatchFakeRollback struct {
	byID map[string]struct {
		batch *domain.ServiceIdentityAutomationBatch
		err   error
	}
}

func (f perBatchFakeRollback) RollbackAtomic(_ context.Context, batchID, _ string, _ time.Time) (*domain.ServiceIdentityAutomationBatch, error) {
	if entry, ok := f.byID[batchID]; ok {
		return entry.batch, entry.err
	}
	return nil, domain.ErrNotFound
}

func TestRollbackBatchesIndependentOutcomes(t *testing.T) {
	executor := perBatchFakeRollback{byID: map[string]struct {
		batch *domain.ServiceIdentityAutomationBatch
		err   error
	}{
		"batch-ok":     {batch: &domain.ServiceIdentityAutomationBatch{ID: "batch-ok", Status: domain.ServiceIdentityAutomationRolledBack}},
		"batch-failed": {err: domain.ErrNotFound},
	}}
	fx := newServiceIdentityServiceFixture()
	batches := &fakeAutomationBatchRepo{}
	svc := NewServiceIdentityAutomationService(fx.identities, batches, fx.svc, fakeAutomationVerifier{nil}, fakeAutomationJudge{nil}, executor, fx.audit)
	out, err := svc.RollbackBatches(context.Background(), []string{"batch-ok", "batch-failed", "batch-ok", "  "}, Actor{UserID: "u-1"})
	if err != nil {
		t.Fatalf("bulk rollback: %v", err)
	}
	if out.SuccessCount != 1 || out.FailedCount != 1 {
		t.Fatalf("per-batch outcomes independent: %+v", out)
	}
	// 去重去空后只有 2 个有效批次。
	if len(out.Items) != 2 {
		t.Fatalf("dedupe and blank filtering: %+v", out.Items)
	}
	if !out.Items[0].OK || out.Items[1].OK {
		t.Fatalf("item ordering follows input: %+v", out.Items)
	}
	if out.Items[1].Message == "" {
		t.Fatalf("failure carries sanitized message: %+v", out.Items[1])
	}
}

func TestRollbackBatchesUnavailableWithoutExecutor(t *testing.T) {
	svc := &ServiceIdentityAutomationService{}
	if _, err := svc.RollbackBatches(context.Background(), []string{"b1"}, Actor{UserID: "u"}); err == nil {
		t.Fatalf("missing executor must report unavailable")
	}
}
