package persistence

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/audit/domain"
	"github.com/google/uuid"
)

// TestOperationAuditCreateChainRoundTrip 钉扎微秒精度修复（2026-12-17）：
// Create 写入的行读回后必须按现行口径验证通过——修复前纳秒入哈希、库存微秒，
// 读回重算几乎必然失配（203 实测 99.87% 断链）。同时校验链接续与 created_at 精度。
func TestOperationAuditCreateChainRoundTrip(t *testing.T) {
	db := openAuditTestPostgres(t)
	repo := NewOperationAuditRepository(db)
	ctx := context.Background()

	runToken := uuid.NewString()[:8]
	ids := make([]string, 0, 3)
	for i := 0; i < 3; i++ {
		audit := &domain.OperationAudit{
			ID:           fmt.Sprintf("pgchain-%s-%d", runToken, i),
			UserID:       "u-test",
			ResourceType: "audit_chain_test",
			ResourceID:   "res-" + runToken,
			Action:       "create",
			Payload:      map[string]any{"i": i, "run": runToken},
		}
		if err := repo.Create(ctx, audit); err != nil {
			t.Fatalf("create audit %d: %v", i, err)
		}
		ids = append(ids, audit.ID)
	}
	// 链尾语义：测试行是当前链尾，删除它们不破坏前缀连续性（无并发写入的测试库前提）。
	t.Cleanup(func() {
		db.Exec("DELETE FROM audit_operation WHERE audit_id LIKE ?", "pgchain-"+runToken+"%")
	})

	rows, err := repo.ListChained(ctx, 0, 0)
	if err != nil {
		t.Fatalf("list chained: %v", err)
	}
	mine := make([]domain.OperationAudit, 0, 3)
	for _, row := range rows {
		for _, id := range ids {
			if row.ID == id {
				mine = append(mine, row)
			}
		}
	}
	if len(mine) != 3 {
		t.Fatalf("expected 3 test rows chained, got %d", len(mine))
	}
	for i, row := range mine {
		if row.CreatedAt.Nanosecond()%1000 != 0 {
			t.Errorf("row %d created_at %d not microsecond aligned", i, row.CreatedAt.Nanosecond())
		}
		if !domain.VerifyChainLink(row.ResourceType, row.ResourceID, row.Action,
			row.UserID, row.Payload, row.CreatedAt, row.PrevHash, row.EntryHash) {
			t.Errorf("row %d entry_hash does not verify after read-back", i)
		}
		if i > 0 && row.PrevHash != mine[i-1].EntryHash {
			t.Errorf("row %d prev_hash does not chain to previous test row", i)
		}
	}
}

// TestRechainRowsPostgres 真实库验证重链写回：行存在则更新哈希并刷新 updated_at，
// 不存在的行跳过计数；幂等重放结果一致。
func TestRechainRowsPostgres(t *testing.T) {
	db := openAuditTestPostgres(t)
	repo := NewOperationAuditRepository(db)
	ctx := context.Background()

	runToken := uuid.NewString()[:8]
	audit := &domain.OperationAudit{
		ID:           "pgrechain-" + runToken,
		UserID:       "u-test",
		ResourceType: "audit_chain_test",
		ResourceID:   "res-" + runToken,
		Action:       "create",
		Payload:      map[string]any{"run": runToken},
	}
	if err := repo.Create(ctx, audit); err != nil {
		t.Fatalf("create audit: %v", err)
	}
	t.Cleanup(func() {
		db.Exec("DELETE FROM audit_operation WHERE audit_id LIKE ?", "pgrechain-"+runToken+"%")
	})

	// 先把 updated_at 回拨到过去：重链后必须被刷新，否则说明 map 更新未维护时间戳。
	if err := db.Exec("UPDATE audit_operation SET updated_at = '2000-01-01 00:00:00+00' WHERE audit_id = ?", audit.ID).Error; err != nil {
		t.Fatalf("backdate updated_at: %v", err)
	}

	newHash := fmt.Sprintf("%064x", time.Now().UnixNano())
	updates := []domain.ChainUpdate{
		{AuditID: audit.ID, PrevHash: "prev-x", EntryHash: newHash},
		{AuditID: "pgrechain-nonexistent", PrevHash: "p", EntryHash: "e"},
	}
	written, err := repo.RechainRows(ctx, updates)
	if err != nil {
		t.Fatalf("rechain rows: %v", err)
	}
	if written != 1 {
		t.Fatalf("expected 1 written (nonexistent skipped), got %d", written)
	}

	rows, err := repo.ListChained(ctx, audit.ChainSeq-1, 1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("read back: rows=%d err=%v", len(rows), err)
	}
	if rows[0].EntryHash != newHash || rows[0].PrevHash != "prev-x" {
		t.Fatalf("rechain not applied: %+v", rows[0])
	}
	if rows[0].UpdatedAt.Year() == 2000 {
		t.Fatalf("updated_at must be refreshed by rechain, got %s", rows[0].UpdatedAt)
	}
}

type pgProbeSummary struct {
	Zebra string `json:"zebra,omitempty"`
	Alpha int    `json:"alpha,omitempty"`
}

// TestOperationAuditPayloadRepresentationRoundTrip 钉扎 canonical 归一化修复（2026-12-17 二轮）：
// 写时 payload 含 typed nil map / struct 指针的行，JSONB 回读后必须按现行口径验证通过——
// 修复前写时 canonical（{} / struct 字段序）与回读 canonical（null / 键序 map）必失配
// （203 实测 259 行 unverifiable 的两类根因）。
func TestOperationAuditPayloadRepresentationRoundTrip(t *testing.T) {
	db := openAuditTestPostgres(t)
	repo := NewOperationAuditRepository(db)
	ctx := context.Background()

	runToken := uuid.NewString()[:8]
	var typedNil map[string]any
	audit := &domain.OperationAudit{
		ID:           "pgrepr-" + runToken,
		UserID:       "u-test",
		ResourceType: "audit_chain_test",
		ResourceID:   "res-" + runToken,
		Action:       "create",
		Payload: map[string]any{
			"query":   typedNil,
			"summary": &pgProbeSummary{Zebra: "z", Alpha: 3},
			"run":     runToken,
		},
	}
	if err := repo.Create(ctx, audit); err != nil {
		t.Fatalf("create audit: %v", err)
	}
	t.Cleanup(func() {
		db.Exec("DELETE FROM audit_operation WHERE audit_id LIKE ?", "pgrepr-"+runToken+"%")
	})

	rows, err := repo.ListChained(ctx, audit.ChainSeq-1, 1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("read back: rows=%d err=%v", len(rows), err)
	}
	row := rows[0]
	// 回读表示确认：typed nil 落库为 null，struct 落库为键序无关的 map。
	if v, ok := row.Payload["query"]; !ok || v != nil {
		t.Fatalf("typed nil query must read back as null: %#v", row.Payload["query"])
	}
	if _, ok := row.Payload["summary"].(map[string]any); !ok {
		t.Fatalf("struct summary must read back as map: %#v", row.Payload["summary"])
	}
	if !domain.VerifyChainLink(row.ResourceType, row.ResourceID, row.Action,
		row.UserID, row.Payload, row.CreatedAt, row.PrevHash, row.EntryHash) {
		t.Fatal("row with divergent write-time representations must verify after read-back")
	}
}

// TestOperationAuditCreateConcurrentChainAppend 钉扎并发审计追加链完整性（2026-12-22 live 修复）：
// 仅锁链尾行时并发 Create 会读到同一链尾并写出相同 chain_seq，触发唯一索引冲突丢审计行；
// 事务级 advisory lock 串行化后，所有并发写入必须全部落库且 chain_seq 连续、哈希链接续。
func TestOperationAuditCreateConcurrentChainAppend(t *testing.T) {
	db := openAuditTestPostgres(t)
	repo := NewOperationAuditRepository(db)
	ctx := context.Background()

	runToken := uuid.NewString()[:8]
	prefix := "pgconcurrent-" + runToken
	const workers = 16
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			audit := &domain.OperationAudit{
				ID:           fmt.Sprintf("%s-%d", prefix, i),
				UserID:       "u-test",
				ResourceType: "audit_chain_test",
				ResourceID:   "res-" + runToken,
				Action:       "create",
				Payload:      map[string]any{"i": i, "run": runToken},
			}
			if err := repo.Create(ctx, audit); err != nil {
				errs <- fmt.Errorf("create %d: %w", i, err)
			}
		}(i)
	}
	t.Cleanup(func() {
		db.Exec("DELETE FROM audit_operation WHERE audit_id LIKE ?", prefix+"%")
	})
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent create failed: %v", err)
	}

	rows, err := repo.ListChained(ctx, 0, 0)
	if err != nil {
		t.Fatalf("list chained: %v", err)
	}
	mine := make([]domain.OperationAudit, 0, workers)
	for _, row := range rows {
		if len(row.ID) >= len(prefix) && row.ID[:len(prefix)] == prefix {
			mine = append(mine, row)
		}
	}
	if len(mine) != workers {
		t.Fatalf("expected %d concurrent rows chained, got %d", workers, len(mine))
	}
	for i, row := range mine {
		if i > 0 {
			if row.ChainSeq != mine[i-1].ChainSeq+1 {
				t.Errorf("row %d chain_seq=%d not contiguous after %d", i, row.ChainSeq, mine[i-1].ChainSeq)
			}
			if row.PrevHash != mine[i-1].EntryHash {
				t.Errorf("row %d prev_hash does not chain to previous row", i)
			}
		}
		if !domain.VerifyChainLink(row.ResourceType, row.ResourceID, row.Action,
			row.UserID, row.Payload, row.CreatedAt, row.PrevHash, row.EntryHash) {
			t.Errorf("row %d entry_hash does not verify after read-back", i)
		}
	}
}
