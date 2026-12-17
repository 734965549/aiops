package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/audit/domain"
)

// legacyNanosHash 复现 2026-12-17 精度修复前的历史哈希口径（纳秒原值入哈希）。
// 该格式是冻结的历史事实——存量行据此写入，取证恢复必须与之逐位兼容；
// 测试独立复现可以交叉验证 domain 层恢复逻辑不是自证循环。
func legacyNanosHash(resourceType, resourceID, action, userID string, payload map[string]any, ts time.Time, prevHash string) string {
	canonical := domain.CanonicalJSON(payload)
	tsStr := ts.UTC().Format(time.RFC3339Nano)
	h := sha256.New()
	h.Write([]byte(resourceType))
	h.Write([]byte{0})
	h.Write([]byte(resourceID))
	h.Write([]byte{0})
	h.Write([]byte(action))
	h.Write([]byte{0})
	h.Write([]byte(userID))
	h.Write([]byte{0})
	h.Write(canonical)
	h.Write([]byte{0})
	h.Write([]byte(tsStr))
	h.Write([]byte{0})
	h.Write([]byte(prevHash))
	return hex.EncodeToString(h.Sum(nil))
}

// legacyDefectRows 构造模拟精度缺陷的链：库存微秒截断时间，entry_hash 按纳秒原值计算。
func legacyDefectRows(t *testing.T, n int) []domain.OperationAudit {
	t.Helper()
	rows := make([]domain.OperationAudit, 0, n)
	prev := ""
	for i := 1; i <= n; i++ {
		original := time.Date(2026, 12, 17, 10, 0, i, 123456789, time.UTC)
		stored := original.Truncate(time.Microsecond)
		payload := map[string]any{"i": i}
		hash := legacyNanosHash("alert", "a-1", "close", "u-1", payload, original, prev)
		rows = append(rows, domain.OperationAudit{
			ID: string(rune('a' + i)), ResourceType: "alert", ResourceID: "a-1",
			Action: "close", UserID: "u-1", Payload: payload, CreatedAt: stored,
			ChainSeq: int64(i), PrevHash: prev, EntryHash: hash,
		})
		prev = hash
	}
	return rows
}

type memRechainWriter struct {
	rows        []domain.OperationAudit
	calls       int
	missingIDs  map[string]bool
	lastBatches []int
}

func (w *memRechainWriter) RechainRows(_ context.Context, updates []domain.ChainUpdate) (int, error) {
	w.calls++
	w.lastBatches = append(w.lastBatches, len(updates))
	written := 0
	for _, u := range updates {
		if w.missingIDs[u.AuditID] {
			continue
		}
		for i := range w.rows {
			if w.rows[i].ID == u.AuditID {
				w.rows[i].PrevHash = u.PrevHash
				w.rows[i].EntryHash = u.EntryHash
				written++
			}
		}
	}
	return written, nil
}

func TestRepairChainLegacyRowsRechained(t *testing.T) {
	rows := legacyDefectRows(t, 5)

	// 修复前：缺陷行在现行口径下全部断链。
	pre, err := VerifyChain(context.Background(), &memScanner{rows: rows}, 0)
	if err != nil {
		t.Fatalf("pre verify: %v", err)
	}
	if pre.Verified != 0 {
		t.Fatalf("legacy defect rows must fail canonical verify before repair, got %d verified", pre.Verified)
	}

	scanner := &memScanner{rows: rows}
	writer := &memRechainWriter{rows: rows, missingIDs: map[string]bool{}}
	report, err := RepairChain(context.Background(), scanner, writer, 2, false)
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if report.Scanned != 5 || report.LegacyAuthentic != 5 {
		t.Fatalf("expected 5 scanned / 5 legacy authentic, got %d/%d", report.Scanned, report.LegacyAuthentic)
	}
	if len(report.Unverifiable) != 0 || report.Aborted {
		t.Fatalf("no unverifiable expected, got %v aborted=%v", report.Unverifiable, report.Aborted)
	}
	if report.Rewritten != 5 {
		t.Fatalf("expected 5 rewritten, got %d", report.Rewritten)
	}
	// 链首 prev_hash 锚定不变（genesis 为空串）。
	if writer.rows[0].PrevHash != "" {
		t.Fatalf("genesis prev_hash must stay empty, got %q", writer.rows[0].PrevHash)
	}
	// 修复后整链在现行口径下完整。
	post, err := VerifyChain(context.Background(), &memScanner{rows: writer.rows}, 0)
	if err != nil {
		t.Fatalf("post verify: %v", err)
	}
	if post.Verified != 5 || len(post.Breaks) != 0 {
		t.Fatalf("post-repair chain must verify 5/5, got %d breaks=%+v", post.Verified, post.Breaks)
	}
	// batch=2 时应分批写回（5 行 → 3 批）。
	if writer.calls != 3 {
		t.Fatalf("expected 3 write batches, got %d", writer.calls)
	}
}

func TestRepairChainIdempotentSecondRun(t *testing.T) {
	rows := legacyDefectRows(t, 3)
	scanner := &memScanner{rows: rows}
	writer := &memRechainWriter{rows: rows, missingIDs: map[string]bool{}}
	if _, err := RepairChain(context.Background(), scanner, writer, 500, false); err != nil {
		t.Fatalf("first repair: %v", err)
	}
	// 第二次：全部 already consistent，无写回。
	writer2 := &memRechainWriter{rows: writer.rows, missingIDs: map[string]bool{}}
	report, err := RepairChain(context.Background(), &memScanner{rows: writer.rows}, writer2, 500, false)
	if err != nil {
		t.Fatalf("second repair: %v", err)
	}
	if report.AlreadyConsistent != 3 || report.Rewritten != 0 {
		t.Fatalf("second run must be no-op, got consistent=%d rewritten=%d", report.AlreadyConsistent, report.Rewritten)
	}
	if report.LegacyAuthentic != 0 {
		t.Fatalf("repaired rows must not classify as legacy, got %d", report.LegacyAuthentic)
	}
}

func TestRepairChainUnverifiableAbortsWithoutForce(t *testing.T) {
	rows := legacyDefectRows(t, 4)
	// 第三行哈希完全被篡改（不在精度窗口内，取证无法解释）。
	rows[2].EntryHash = "0000000000000000000000000000000000000000000000000000000000000000"

	scanner := &memScanner{rows: rows}
	writer := &memRechainWriter{rows: rows, missingIDs: map[string]bool{}}
	report, err := RepairChain(context.Background(), scanner, writer, 500, false)
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if !report.Aborted {
		t.Fatal("expected abort when unverifiable rows exist without force")
	}
	if len(report.Unverifiable) != 1 || report.Unverifiable[0] != rows[2].ID {
		t.Fatalf("expected row %s unverifiable, got %v", rows[2].ID, report.Unverifiable)
	}
	if report.Rewritten != 0 || writer.calls != 0 {
		t.Fatalf("aborted repair must not write, got rewritten=%d calls=%d", report.Rewritten, writer.calls)
	}

	// force 后写回并如实报告。
	writer2 := &memRechainWriter{rows: rows, missingIDs: map[string]bool{}}
	report2, err := RepairChain(context.Background(), &memScanner{rows: rows}, writer2, 500, true)
	if err != nil {
		t.Fatalf("forced repair: %v", err)
	}
	if report2.Aborted || report2.Rewritten != 4 {
		t.Fatalf("forced repair must rewrite all rows, got aborted=%v rewritten=%d", report2.Aborted, report2.Rewritten)
	}
	if len(report2.Unverifiable) != 1 {
		t.Fatalf("unverifiable must still be reported under force, got %v", report2.Unverifiable)
	}
	post, err := VerifyChain(context.Background(), &memScanner{rows: writer2.rows}, 0)
	if err != nil {
		t.Fatalf("post verify: %v", err)
	}
	if len(post.Breaks) != 0 {
		t.Fatalf("post-repair chain must be intact, got %+v", post.Breaks)
	}
}

func TestRepairChainTruncatedHeadAnchorPreserved(t *testing.T) {
	rows := legacyDefectRows(t, 5)
	// 模拟保留清理删除前两条：链头 prev_hash 非空（指向已不在库的前缀）。
	rows = rows[2:]
	scanner := &memScanner{rows: rows}
	writer := &memRechainWriter{rows: rows, missingIDs: map[string]bool{}}
	originalHeadPrev := rows[0].PrevHash
	report, err := RepairChain(context.Background(), scanner, writer, 500, false)
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if report.Rewritten != 3 {
		t.Fatalf("expected 3 rewritten, got %d", report.Rewritten)
	}
	if writer.rows[0].PrevHash != originalHeadPrev {
		t.Fatalf("head anchor prev_hash must be preserved, got %q want %q", writer.rows[0].PrevHash, originalHeadPrev)
	}
	// 修复后校验：head_truncated 标记保留，但无断点。
	post, err := VerifyChain(context.Background(), &memScanner{rows: writer.rows}, 0)
	if err != nil {
		t.Fatalf("post verify: %v", err)
	}
	if !post.HeadTruncated {
		t.Fatal("head_truncated marker must be preserved after repair")
	}
	if len(post.Breaks) != 0 || post.Verified != 3 {
		t.Fatalf("post-repair must verify 3/0 breaks, got %d/%+v", post.Verified, post.Breaks)
	}
}

func TestRepairChainMixedLegacyAndConsistentRows(t *testing.T) {
	rows := legacyDefectRows(t, 2)
	// 追加两行"修复后写入"的行：按现行微秒口径接链（prev 指向存量 legacy 尾哈希）。
	prev := rows[len(rows)-1].EntryHash
	for i := 3; i <= 4; i++ {
		ts := time.Date(2026, 12, 17, 11, 0, i, 456789000, time.UTC)
		payload := map[string]any{"i": i}
		hash := domain.ComputeEntryHash("alert", "a-1", "close", "u-1", payload, ts, prev)
		rows = append(rows, domain.OperationAudit{
			ID: string(rune('a' + i)), ResourceType: "alert", ResourceID: "a-1",
			Action: "close", UserID: "u-1", Payload: payload, CreatedAt: ts,
			ChainSeq: int64(i), PrevHash: prev, EntryHash: hash,
		})
		prev = hash
	}
	scanner := &memScanner{rows: rows}
	writer := &memRechainWriter{rows: rows, missingIDs: map[string]bool{}}
	report, err := RepairChain(context.Background(), scanner, writer, 500, false)
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if report.LegacyAuthentic != 2 || report.AlreadyConsistent != 2 {
		t.Fatalf("expected 2 legacy + 2 consistent, got %d/%d", report.LegacyAuthentic, report.AlreadyConsistent)
	}
	// 一致性行自身哈希不变，但 prev 指向的 legacy 行重链后必须级联更新——4 行全部写回。
	if report.Rewritten != 4 {
		t.Fatalf("expected 4 rewritten (cascade), got %d", report.Rewritten)
	}
	post, err := VerifyChain(context.Background(), &memScanner{rows: writer.rows}, 0)
	if err != nil {
		t.Fatalf("post verify: %v", err)
	}
	if post.Verified != 4 || len(post.Breaks) != 0 {
		t.Fatalf("post-repair must verify 4/0, got %d/%+v", post.Verified, post.Breaks)
	}
}

func TestRepairChainConcurrentDeleteSkipped(t *testing.T) {
	rows := legacyDefectRows(t, 3)
	scanner := &memScanner{rows: rows}
	writer := &memRechainWriter{rows: rows, missingIDs: map[string]bool{rows[1].ID: true}}
	report, err := RepairChain(context.Background(), scanner, writer, 500, false)
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	// 第二行模拟修复期间被并发清理：写回 2 行但不作为错误。
	if report.Rewritten != 2 {
		t.Fatalf("expected 2 rewritten (one missing), got %d", report.Rewritten)
	}
}

func TestRepairChainEmptyChain(t *testing.T) {
	scanner := &memScanner{rows: nil}
	writer := &memRechainWriter{missingIDs: map[string]bool{}}
	report, err := RepairChain(context.Background(), scanner, writer, 500, false)
	if err != nil {
		t.Fatalf("repair: %v", err)
	}
	if report.Scanned != 0 || report.Rewritten != 0 || report.Aborted {
		t.Fatalf("empty chain must be no-op, got %+v", report)
	}
}

// 2026-12-17 二轮修复：payload 表示分歧行仅靠变体重建命中，且单独计数。
func TestRepairChainPayloadVariantRowsClassifiedSeparately(t *testing.T) {
	// 构造两行 legacy 链：一行纯精度缺陷（variant 0 命中），
	// 一行 typed nil 分歧（写时 query 为 typed nil map，canonical 为 {}）。
	rows := make([]domain.OperationAudit, 0, 2)
	prev := ""

	writeTime1 := time.Date(2026, 12, 10, 8, 0, 0, 111222333, time.UTC)
	payload1 := map[string]any{"i": 1}
	hash1 := legacyNanosHash("alert", "a-1", "close", "u-1", payload1, writeTime1, prev)
	rows = append(rows, domain.OperationAudit{
		ID: "r1", ResourceType: "alert", ResourceID: "a-1", Action: "close", UserID: "u-1",
		Payload: payload1, CreatedAt: writeTime1.Truncate(time.Microsecond),
		ChainSeq: 1, PrevHash: prev, EntryHash: hash1,
	})
	prev = hash1

	// 写时 payload 含 typed nil map；回读形式为 nil。
	var typedNil map[string]any
	writePayload2 := map[string]any{"tool": "metrics.query", "query": typedNil}
	writeTime2 := time.Date(2026, 12, 10, 8, 1, 0, 444555666, time.UTC)
	hash2 := legacyNanosHash("ai", "s-1", "tool_invoke", "u-1", writePayload2, writeTime2, prev)
	readBack2 := map[string]any{"tool": "metrics.query", "query": nil}
	rows = append(rows, domain.OperationAudit{
		ID: "r2", ResourceType: "ai", ResourceID: "s-1", Action: "tool_invoke", UserID: "u-1",
		Payload: readBack2, CreatedAt: writeTime2.Truncate(time.Microsecond),
		ChainSeq: 2, PrevHash: prev, EntryHash: hash2,
	})

	scanner := &memScanner{rows: rows}
	writer := &memRechainWriter{rows: rows}

	// 无 rebuilder：r2 不可验证并中止。
	report, err := RepairChain(context.Background(), scanner, writer, 100, false)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Aborted || len(report.Unverifiable) != 1 || report.Unverifiable[0] != "r2" {
		t.Fatalf("without rebuilder the divergent row must be unverifiable: %+v", report)
	}
	if report.LegacyAuthentic != 1 {
		t.Fatalf("plain precision row must remain legacy authentic: %+v", report)
	}

	// 注册 typed nil 重建器：r2 命中且按变体单独计数。
	rebuilder := func(row domain.OperationAudit) map[string]any {
		if row.Action != "tool_invoke" {
			return nil
		}
		if v, ok := row.Payload["query"]; !ok || v != nil {
			return nil
		}
		cp := map[string]any{}
		for k, v := range row.Payload {
			cp[k] = v
		}
		cp["query"] = map[string]any{}
		return cp
	}
	scanner2 := &memScanner{rows: rows}
	writer2 := &memRechainWriter{rows: rows}
	report2, err := RepairChain(context.Background(), scanner2, writer2, 100, false, rebuilder)
	if err != nil {
		t.Fatal(err)
	}
	if report2.Aborted || len(report2.Unverifiable) != 0 {
		t.Fatalf("with rebuilder no row must remain unverifiable: %+v", report2)
	}
	if report2.LegacyAuthentic != 2 || report2.LegacyPayloadVariant != 1 {
		t.Fatalf("variant hits must be counted separately: %+v", report2)
	}
	if report2.Rewritten == 0 {
		t.Fatal("rechain must rewrite legacy rows once all are explained")
	}
}
