package application

import (
	"context"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/audit/domain"
)

type memScanner struct{ rows []domain.OperationAudit }

func (s *memScanner) ListChained(_ context.Context, afterSeq int64, limit int) ([]domain.OperationAudit, error) {
	out := make([]domain.OperationAudit, 0)
	for _, row := range s.rows {
		if row.ChainSeq > afterSeq {
			out = append(out, row)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func chainedRows(t *testing.T, n int) []domain.OperationAudit {
	t.Helper()
	rows := make([]domain.OperationAudit, 0, n)
	prev := ""
	ts := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	for i := 1; i <= n; i++ {
		payload := map[string]any{"i": i}
		hash := domain.ComputeEntryHash("alert", "a-1", "close", "u-1", payload, ts, prev)
		rows = append(rows, domain.OperationAudit{
			ID: string(rune('a' + i)), ResourceType: "alert", ResourceID: "a-1",
			Action: "close", UserID: "u-1", Payload: payload, CreatedAt: ts,
			ChainSeq: int64(i), PrevHash: prev, EntryHash: hash,
		})
		prev = hash
	}
	return rows
}

func TestVerifyChainIntact(t *testing.T) {
	scanner := &memScanner{rows: chainedRows(t, 10)}
	result, err := VerifyChain(context.Background(), scanner, 0)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if result.Scanned != 10 || result.Verified != 10 {
		t.Fatalf("expected 10/10 verified, got %d/%d", result.Verified, result.Scanned)
	}
	if len(result.Breaks) != 0 {
		t.Fatalf("unexpected breaks: %+v", result.Breaks)
	}
	if result.HeadTruncated {
		t.Fatal("genesis chain must not be head truncated")
	}
}

func TestVerifyChainDetectsTamperedPayload(t *testing.T) {
	rows := chainedRows(t, 5)
	rows[2].Payload = map[string]any{"i": 999} // 篡改第三条内容
	scanner := &memScanner{rows: rows}
	result, err := VerifyChain(context.Background(), scanner, 0)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if len(result.Breaks) == 0 {
		t.Fatal("expected break on tampered payload")
	}
}

func TestVerifyChainDetectsSequenceGap(t *testing.T) {
	rows := chainedRows(t, 5)
	// 删除中间行（chain_seq 3）：第 4 行 prev_hash 仍指向第 3 行哈希，与第 2 行不连续
	rows = append(rows[:2], rows[3:]...)
	scanner := &memScanner{rows: rows}
	result, err := VerifyChain(context.Background(), scanner, 0)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	found := false
	for _, b := range result.Breaks {
		if b.Reason != "" && len(result.Breaks) > 0 {
			found = true
		}
	}
	if !found {
		t.Fatal("expected continuity break after row deletion")
	}
}

func TestVerifyChainTruncatedHeadNotBreak(t *testing.T) {
	rows := chainedRows(t, 5)
	rows = rows[2:] // 保留清理掉前两条：链头 prev_hash 非空
	scanner := &memScanner{rows: rows}
	result, err := VerifyChain(context.Background(), scanner, 0)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !result.HeadTruncated {
		t.Fatal("expected head_truncated marker")
	}
	if len(result.Breaks) != 0 {
		t.Fatalf("retention-truncated head must not count as break, got %+v", result.Breaks)
	}
	// 剩余行自一致性与连续性仍全部验证
	if result.Verified != 3 {
		t.Fatalf("expected 3 verified, got %d", result.Verified)
	}
}

func TestVerifyChainMaxEntriesTruncates(t *testing.T) {
	scanner := &memScanner{rows: chainedRows(t, 10)}
	result, err := VerifyChain(context.Background(), scanner, 4)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if result.Scanned != 4 || !result.Truncated {
		t.Fatalf("expected 4 scanned truncated, got %d/%v", result.Scanned, result.Truncated)
	}
}
