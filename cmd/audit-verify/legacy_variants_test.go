package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	assetapp "github.com/734965549/aiops/internal/asset/application"
	"github.com/734965549/aiops/internal/audit/domain"
)

// 端到端复现：模拟写时内存 payload 经 raw canonical 计算 legacy 哈希（纳秒时间），
// 回读表示（JSONB roundtrip）+ 重建变体必须命中取证恢复。
// 这复刻了 203 实测 259 行 unverifiable 的两类根因（247 tool_invoke + 12 sync_finished）。

// legacyWriteHash 模拟修复前写路径：raw canonical + 原值时间，0 字节分隔的 sha256。
// 该格式是历史冻结口径（legacy 取证的意义就是复现它），测试内独立实现不依赖 domain 未导出函数。
func legacyWriteHash(resourceType, resourceID, action, userID string, writePayload map[string]any, writeTime time.Time, prevHash string) string {
	h := sha256.New()
	for _, part := range [][]byte{
		[]byte(resourceType), []byte(resourceID), []byte(action), []byte(userID),
		domain.CanonicalJSON(writePayload), []byte(writeTime.UTC().Format(time.RFC3339Nano)),
	} {
		h.Write(part)
		h.Write([]byte{0})
	}
	h.Write([]byte(prevHash))
	return hex.EncodeToString(h.Sum(nil))
}

// jsonbReadBack 模拟 JSONB 落库回读：marshal（json.Marshal 语义）→ unmarshal 为纯 JSON 值。
func jsonbReadBack(t *testing.T, writePayload map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(writePayload)
	if err != nil {
		t.Fatalf("marshal write payload: %v", err)
	}
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal read-back: %v", err)
	}
	return out
}

func TestToolInvokeTypedNilQueryReconstructionHits(t *testing.T) {
	writeTime := time.Date(2026, 12, 10, 8, 30, 0, 461697123, time.UTC)
	dbTime := writeTime.Truncate(time.Microsecond)

	// 写时：metricAuditQuery 返回 typed nil map 放在 query 键。
	var typedNil map[string]any
	writePayload := map[string]any{"tool": "metrics.query", "result": "ok", "query": typedNil}
	entryHash := legacyWriteHash("ai", "sess-1", "tool_invoke", "u-1", writePayload, writeTime, "prev")

	readBack := jsonbReadBack(t, writePayload)
	if readBack["query"] != nil {
		t.Fatalf("read-back query must be null, got %#v", readBack["query"])
	}
	row := domain.OperationAudit{
		ResourceType: "ai", ResourceID: "sess-1", Action: "tool_invoke", UserID: "u-1",
		Payload: readBack, CreatedAt: dbTime, PrevHash: "prev", EntryHash: entryHash,
	}
	variant := rebuildToolInvokeTypedNilQuery(row)
	if variant == nil {
		t.Fatal("rebuilder must produce a variant for null-query tool_invoke row")
	}
	if _, ok := variant["query"].(map[string]any); !ok {
		t.Fatalf("variant query must be restored as empty object: %#v", variant["query"])
	}
	_, variantIdx, ok := domain.RecoverLegacyEntryHash("ai", "sess-1", "tool_invoke", "u-1",
		[]map[string]any{readBack, variant}, dbTime, "prev", entryHash)
	if !ok || variantIdx != 1 {
		t.Fatalf("typed-nil reconstruction must hit legacy hash: ok=%v idx=%d", ok, variantIdx)
	}

	// 非 null query / 非 tool_invoke 不产生变体。
	rowHasQuery := row
	rowHasQuery.Payload = map[string]any{"query": map[string]any{"metric": "x"}}
	if rebuildToolInvokeTypedNilQuery(rowHasQuery) != nil {
		t.Fatal("non-null query must not produce a variant")
	}
	rowOther := row
	rowOther.Action = "sync_finished"
	if rebuildToolInvokeTypedNilQuery(rowOther) != nil {
		t.Fatal("other actions must not produce a variant")
	}
}

func TestSyncFinishedStructSummaryReconstructionHits(t *testing.T) {
	writeTime := time.Date(2026, 12, 8, 11, 48, 43, 46611234, time.UTC)
	dbTime := writeTime.Truncate(time.Microsecond)

	// 写时：summary 为 struct 指针，含嵌套 scopes 结构体切片。
	writePayload := map[string]any{
		"account_id": "acc-1", "provider": "huawei", "status": "success",
		"summary": &assetapp.SyncBatchSummaryDTO{
			SyncMode: "hybrid", CESTotal: 42, DiscoveredCount: 40,
			Scopes: []assetapp.SyncBatchScopeSummaryDTO{
				{Region: "cn-south-1", DiscoveredCount: 40},
			},
		},
	}
	entryHash := legacyWriteHash("asset_sync_batch", "batch-1", "sync_finished", "u-1", writePayload, writeTime, "prev")

	readBack := jsonbReadBack(t, writePayload)
	if _, ok := readBack["summary"].(map[string]any); !ok {
		t.Fatalf("read-back summary must be a map: %#v", readBack["summary"])
	}
	row := domain.OperationAudit{
		ResourceType: "asset_sync_batch", ResourceID: "batch-1", Action: "sync_finished", UserID: "u-1",
		Payload: readBack, CreatedAt: dbTime, PrevHash: "prev", EntryHash: entryHash,
	}
	variant := rebuildSyncFinishedStructSummary(row)
	if variant == nil {
		t.Fatal("rebuilder must produce a variant for struct-summary sync_finished row")
	}
	if _, ok := variant["summary"].(*assetapp.SyncBatchSummaryDTO); !ok {
		t.Fatalf("variant summary must be restored as struct pointer: %#v", variant["summary"])
	}
	// 变体 raw canonical 必须与写时字节一致——这是取证命中的充要条件。
	writeCanonical := domain.CanonicalJSON(writePayload)
	variantCanonical := domain.CanonicalJSON(variant)
	if string(writeCanonical) != string(variantCanonical) {
		t.Fatalf("reconstructed canonical must byte-equal write-time canonical:\nwrite:   %s\nvariant: %s", writeCanonical, variantCanonical)
	}
	_, variantIdx, hit := domain.RecoverLegacyEntryHash("asset_sync_batch", "batch-1", "sync_finished", "u-1",
		[]map[string]any{readBack, variant}, dbTime, "prev", entryHash)
	if !hit || variantIdx != 1 {
		t.Fatalf("struct reconstruction must hit legacy hash: hit=%v idx=%d", hit, variantIdx)
	}

	// 无 summary / 非 map summary / 其他 action 不产生变体。
	rowNoSummary := row
	rowNoSummary.Payload = map[string]any{"status": "success"}
	if rebuildSyncFinishedStructSummary(rowNoSummary) != nil {
		t.Fatal("missing summary must not produce a variant")
	}
	rowOther := row
	rowOther.Action = "tool_invoke"
	if rebuildSyncFinishedStructSummary(rowOther) != nil {
		t.Fatal("other actions must not produce a variant")
	}
}
