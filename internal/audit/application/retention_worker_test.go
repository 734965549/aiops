package application

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/audit/domain"
)

type memRetentionStore struct {
	deleted []int
	rows    int
}

func (s *memRetentionStore) ListOlderThan(_ context.Context, _ time.Time, limit int) ([]domain.OperationAudit, error) {
	if s.rows <= 0 {
		return nil, nil
	}
	n := s.rows
	if n > limit {
		n = limit
	}
	out := make([]domain.OperationAudit, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, domain.OperationAudit{ID: fmt.Sprintf("audit-%d", i), CreatedAt: time.Now().UTC()})
	}
	return out, nil
}

func (s *memRetentionStore) DeleteByAuditIDs(_ context.Context, ids []string) (int, error) {
	n := len(ids)
	if n > s.rows {
		n = s.rows
	}
	s.rows -= n
	s.deleted = append(s.deleted, n)
	return n, nil
}

func (s *memRetentionStore) DeleteOlderThan(_ context.Context, _ time.Time, limit int) (int, bool, error) {
	if s.rows <= 0 {
		return 0, false, nil
	}
	n := s.rows
	if n > limit {
		n = limit
	}
	s.rows -= n
	s.deleted = append(s.deleted, n)
	return n, s.rows > 0, nil
}

type memAuditWriter struct{ records []RecordInput }

func (w *memAuditWriter) Record(_ context.Context, in RecordInput) error {
	w.records = append(w.records, in)
	return nil
}

func TestRetentionWorkerDeletesInBatchesAndWritesWitness(t *testing.T) {
	store := &memRetentionStore{rows: 1200}
	audit := &memAuditWriter{}
	w := NewRetentionWorker(store, audit, 30)
	w.RunOnce(context.Background())

	total := 0
	for _, n := range store.deleted {
		total += n
	}
	if total != 1200 {
		t.Fatalf("expected 1200 deleted, got %d", total)
	}
	if len(store.deleted) < 2 {
		t.Fatalf("expected batched deletion, got %v", store.deleted)
	}
	if len(audit.records) != 1 {
		t.Fatalf("expected one witness audit, got %d", len(audit.records))
	}
	rec := audit.records[0]
	if rec.Action != "audit_retention_cleanup" {
		t.Fatalf("unexpected action %s", rec.Action)
	}
	if rec.Payload["deleted"].(int) != 1200 || rec.Payload["days"].(int) != 30 {
		t.Fatalf("witness payload wrong: %+v", rec.Payload)
	}
}

func TestRetentionWorkerNoRowsNoWitness(t *testing.T) {
	store := &memRetentionStore{rows: 0}
	audit := &memAuditWriter{}
	w := NewRetentionWorker(store, audit, 30)
	w.RunOnce(context.Background())
	if len(audit.records) != 0 {
		t.Fatal("no deletion must not write witness")
	}
}

func TestRetentionWorkerDisabledWithoutDays(t *testing.T) {
	w := NewRetentionWorker(&memRetentionStore{rows: 5}, &memAuditWriter{}, 0)
	w.Start(context.Background(), time.Millisecond) // days=0 不启动
	if !w.WaitContext(context.Background()) {
		t.Fatal("expected clean shutdown")
	}
}
