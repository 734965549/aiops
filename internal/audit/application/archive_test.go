package application

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/734965549/aiops/internal/audit/domain"
)

// buildChain 构造 n 条哈希连续的已链化审计行（首行 prev_hash 为空=链首语义）。
func buildChain(n int) []domain.OperationAudit {
	rows := make([]domain.OperationAudit, 0, n)
	prev := ""
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		created := base.Add(time.Duration(i) * time.Minute)
		row := domain.OperationAudit{
			ID:           chainID(i),
			UserID:       "user-1",
			ResourceType: "alert",
			ResourceID:   "alert-1",
			Action:       "close",
			Payload:      map[string]any{"seq": float64(i)},
			CreatedAt:    created,
			ChainSeq:     int64(i + 1),
			PrevHash:     prev,
		}
		row.EntryHash = domain.ComputeEntryHash(row.ResourceType, row.ResourceID, row.Action,
			row.UserID, row.Payload, row.CreatedAt, row.PrevHash)
		prev = row.EntryHash
		rows = append(rows, row)
	}
	return rows
}

func chainID(i int) string {
	return fmt.Sprintf("audit-%04d", i)
}

func exportRows(t *testing.T, dir string, rows []domain.OperationAudit) string {
	t.Helper()
	path, err := NewArchiver(dir).Export(rows, time.Now().UTC())
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	return path
}

func TestArchiverExportWritesValidJSONL(t *testing.T) {
	dir := t.TempDir()
	rows := buildChain(3)
	path := exportRows(t, dir, rows)

	if filepath.Dir(path) != dir {
		t.Fatalf("archive not in target dir: %s", path)
	}
	// 原子写入：正式文件存在且目录无 .tmp 残留。
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("tmp residue found: %s", e.Name())
		}
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(content)), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines, got %d", len(lines))
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatalf("line 0 invalid json: %v", err)
	}
	for _, key := range []string{"audit_id", "resource_type", "action", "payload", "created_at", "chain_seq", "prev_hash", "entry_hash"} {
		if _, ok := rec[key]; !ok {
			t.Fatalf("missing key %s in archive record", key)
		}
	}
	// created_at 必须是 UTC RFC3339Nano，与哈希输入精度一致。
	if _, err := time.Parse(time.RFC3339Nano, rec["created_at"].(string)); err != nil {
		t.Fatalf("created_at not rfc3339nano: %v", err)
	}
}

func TestArchiverRejectsEmptyRows(t *testing.T) {
	if _, err := NewArchiver(t.TempDir()).Export(nil, time.Now().UTC()); err == nil {
		t.Fatal("empty export must fail")
	}
}

func TestArchiveRoundTripVerifiesClean(t *testing.T) {
	dir := t.TempDir()
	exportRows(t, dir, buildChain(10))

	scanner, err := LoadArchiveScanner(dir)
	if err != nil {
		t.Fatal(err)
	}
	result, err := VerifyChain(context.Background(), scanner, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Breaks) != 0 {
		t.Fatalf("clean archive must verify without breaks: %+v", result.Breaks)
	}
	if result.Verified != 10 || result.Scanned != 10 {
		t.Fatalf("expected 10/10 verified, got %d/%d", result.Verified, result.Scanned)
	}
	// 链首 prev_hash 为空：head_truncated 应为 false。
	if result.HeadTruncated {
		t.Fatal("genesis chain must not be head_truncated")
	}
}

func TestArchiveTamperingDetected(t *testing.T) {
	dir := t.TempDir()
	path := exportRows(t, dir, buildChain(5))

	// 篡改第 3 行 payload（seq 2 -> 999）再重读：entry_hash 不再匹配。
	content, _ := os.ReadFile(path)
	lines := strings.Split(string(content), "\n")
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[2]), &rec); err != nil {
		t.Fatal(err)
	}
	rec["payload"] = map[string]any{"seq": float64(999)}
	tampered, _ := json.Marshal(rec)
	lines[2] = string(tampered)
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o640); err != nil {
		t.Fatal(err)
	}

	scanner, err := LoadArchiveScanner(dir)
	if err != nil {
		t.Fatal(err)
	}
	result, err := VerifyChain(context.Background(), scanner, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Breaks) == 0 {
		t.Fatal("tampered archive must produce breaks")
	}
}

func TestArchiveDedupesRepeatedSegments(t *testing.T) {
	dir := t.TempDir()
	rows := buildChain(5)
	// 模拟删除失败重试：同一批行导出两次（两个文件）。
	exportRows(t, dir, rows)
	time.Sleep(time.Millisecond) // 文件名纳秒唯一性
	exportRows(t, dir, rows)

	scanner, err := LoadArchiveScanner(dir)
	if err != nil {
		t.Fatal(err)
	}
	result, err := VerifyChain(context.Background(), scanner, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Breaks) != 0 {
		t.Fatalf("duplicated segments must dedupe, not break: %+v", result.Breaks)
	}
	if result.Verified != 5 {
		t.Fatalf("expected 5 verified after dedupe, got %d", result.Verified)
	}
}

func TestArchiveUnchainedRowsSkippedInVerification(t *testing.T) {
	dir := t.TempDir()
	rows := buildChain(3)
	// 附加一行未链化存量行（chain_seq=0）：归档留档但不参与链校验。
	unchained := domain.OperationAudit{
		ID: "audit-legacy", UserID: "user-1", ResourceType: "alert", ResourceID: "alert-0",
		Action: "close", Payload: map[string]any{}, CreatedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
	}
	exportRows(t, dir, append([]domain.OperationAudit{unchained}, rows...))

	scanner, err := LoadArchiveScanner(dir)
	if err != nil {
		t.Fatal(err)
	}
	result, err := VerifyChain(context.Background(), scanner, 0)
	if err != nil {
		t.Fatal(err)
	}
	if result.Scanned != 3 {
		t.Fatalf("unchained row must not be scanned as chain entry, got scanned=%d", result.Scanned)
	}
	if len(result.Breaks) != 0 {
		t.Fatalf("unexpected breaks: %+v", result.Breaks)
	}
}

func TestArchiveMidChainSegmentHeadTruncated(t *testing.T) {
	dir := t.TempDir()
	rows := buildChain(5)[2:] // 从链中段开始的归档段：首行 prev_hash 非空
	exportRows(t, dir, rows)

	scanner, err := LoadArchiveScanner(dir)
	if err != nil {
		t.Fatal(err)
	}
	result, err := VerifyChain(context.Background(), scanner, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !result.HeadTruncated {
		t.Fatal("mid-chain segment must mark head_truncated")
	}
	if len(result.Breaks) != 0 {
		t.Fatalf("mid-chain segment internal continuity must hold: %+v", result.Breaks)
	}
}

// --- worker 归档模式 ---

func TestRetentionWorkerArchiveModeExportsBeforeDelete(t *testing.T) {
	dir := t.TempDir()
	store := &memRetentionStore{rows: 3}
	audit := &memAuditWriter{}
	w := NewRetentionWorker(store, audit, 30)
	w.SetArchiver(NewArchiver(dir))
	w.RunOnce(context.Background())

	entries, _ := os.ReadDir(dir)
	jsonlCount := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".jsonl") {
			jsonlCount++
		}
	}
	if jsonlCount == 0 {
		t.Fatal("archive mode must export files before deletion")
	}
	if len(audit.records) != 1 {
		t.Fatalf("expected witness, got %d", len(audit.records))
	}
	rec := audit.records[0]
	if rec.Payload["archived"] == nil {
		t.Fatalf("witness must record archived count: %+v", rec.Payload)
	}
	if rec.Payload["archive_dir"] != dir {
		t.Fatalf("witness must record archive dir: %+v", rec.Payload)
	}
}

func TestRetentionWorkerArchiveExportFailureIsFailClosed(t *testing.T) {
	// 归档目录路径被同名文件占用：MkdirAll 失败 -> Export 失败 -> 整轮放弃删除。
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocker, []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}
	store := &memRetentionStore{rows: 3}
	audit := &memAuditWriter{}
	w := NewRetentionWorker(store, audit, 30)
	w.SetArchiver(NewArchiver(filepath.Join(blocker, "sub")))
	w.RunOnce(context.Background())

	if store.rows != 3 {
		t.Fatalf("export failure must not delete anything (fail-closed), rows=%d", store.rows)
	}
	if len(store.deleted) != 0 {
		t.Fatalf("no delete batch expected, got %v", store.deleted)
	}
	if len(audit.records) != 0 {
		t.Fatal("aborted round must not write witness")
	}
}

func TestRetentionWorkerNoArchiveOmitsPayloadFields(t *testing.T) {
	store := &memRetentionStore{rows: 2}
	audit := &memAuditWriter{}
	w := NewRetentionWorker(store, audit, 30)
	w.RunOnce(context.Background())
	if len(audit.records) != 1 {
		t.Fatal("expected witness")
	}
	if _, ok := audit.records[0].Payload["archived"]; ok {
		t.Fatal("non-archive mode must not carry archived field")
	}
}
