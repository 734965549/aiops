package domain

import (
	"testing"
	"time"
)

func TestComputeEntryHashDeterministicAcrossKeyOrder(t *testing.T) {
	ts := time.Date(2026, 12, 7, 10, 0, 0, 123456789, time.UTC)
	p1 := map[string]any{"b": 2, "a": "x", "nested": map[string]any{"z": 1, "y": true}}
	p2 := map[string]any{"nested": map[string]any{"y": true, "z": 1}, "a": "x", "b": 2}
	h1 := ComputeEntryHash("alert", "a-1", "close", "u-1", p1, ts, "")
	h2 := ComputeEntryHash("alert", "a-1", "close", "u-1", p2, ts, "")
	if h1 != h2 {
		t.Fatalf("key order must not affect hash: %s vs %s", h1, h2)
	}
	if len(h1) != 64 {
		t.Fatalf("expected sha256 hex len 64, got %d", len(h1))
	}
}

func TestComputeEntryHashChangesWithPrevHash(t *testing.T) {
	ts := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	h1 := ComputeEntryHash("alert", "a-1", "close", "u-1", nil, ts, "")
	h2 := ComputeEntryHash("alert", "a-1", "close", "u-1", nil, ts, "abc")
	if h1 == h2 {
		t.Fatal("prev_hash must affect entry hash")
	}
}

func TestComputeEntryHashNormalizesCreatedAtUTC(t *testing.T) {
	utc := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	loc := time.FixedZone("CST", 8*3600)
	same := utc.In(loc)
	h1 := ComputeEntryHash("alert", "a-1", "close", "u-1", nil, utc, "")
	h2 := ComputeEntryHash("alert", "a-1", "close", "u-1", nil, same, "")
	if h1 != h2 {
		t.Fatal("same instant in different zones must hash equal")
	}
}

func TestVerifyChainLink(t *testing.T) {
	ts := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	payload := map[string]any{"detail": "x"}
	hash := ComputeEntryHash("alert", "a-1", "close", "u-1", payload, ts, "prev")
	if !VerifyChainLink("alert", "a-1", "close", "u-1", payload, ts, "prev", hash) {
		t.Fatal("expected link verify pass")
	}
	if VerifyChainLink("alert", "a-1", "close", "u-1", payload, ts, "tampered", hash) {
		t.Fatal("expected link verify fail on tampered prev_hash")
	}
	if VerifyChainLink("alert", "a-1", "close", "u-1", map[string]any{"detail": "y"}, ts, "prev", hash) {
		t.Fatal("expected link verify fail on tampered payload")
	}
}

func TestCanonicalJSONKeysSorted(t *testing.T) {
	got := string(CanonicalJSON(map[string]any{"b": 1, "a": 2}))
	if got != `{"a":2,"b":1}` {
		t.Fatalf("unexpected canonical form: %s", got)
	}
}

// 微秒精度契约：同一微秒内的纳秒时间必须哈希相等——
// 否则 timestamptz 落库（微秒）后读回重算必失配（2026-12-17 修复钉扎）。
func TestComputeEntryHashTruncatesToMicrosecond(t *testing.T) {
	base := time.Date(2026, 12, 17, 10, 0, 0, 123456000, time.UTC)
	h0 := ComputeEntryHash("alert", "a-1", "close", "u-1", nil, base, "")
	for _, nanos := range []int{1, 123, 999} {
		within := base.Add(time.Duration(nanos) * time.Nanosecond)
		if got := ComputeEntryHash("alert", "a-1", "close", "u-1", nil, within, ""); got != h0 {
			t.Fatalf("+%dns must hash equal to microsecond base: %s vs %s", nanos, got, h0)
		}
	}
	nextMicro := base.Add(time.Microsecond)
	if got := ComputeEntryHash("alert", "a-1", "close", "u-1", nil, nextMicro, ""); got == h0 {
		t.Fatal("different microsecond must produce different hash")
	}
}

func TestRecoverLegacyPrecisionTime(t *testing.T) {
	// 模拟修复前写入：纳秒时间入哈希，库存截断微秒。
	original := time.Date(2026, 12, 17, 10, 0, 0, 123456789, time.UTC)
	stored := original.Truncate(time.Microsecond)
	payload := map[string]any{"detail": "x"}
	legacyHash := computeEntryHashExact("alert", "a-1", "close", "u-1", payload, original, "prev")

	// 现行口径（微秒截断）必然失配——这正是缺陷本身。
	if VerifyChainLink("alert", "a-1", "close", "u-1", payload, stored, "prev", legacyHash) {
		t.Fatal("legacy nanos hash must not verify under microsecond-canonical rules")
	}
	// 取证恢复命中并还原原始纳秒时间。
	recovered, ok := RecoverLegacyPrecisionTime("alert", "a-1", "close", "u-1", payload, stored, "prev", legacyHash)
	if !ok {
		t.Fatal("expected legacy recovery hit")
	}
	if !recovered.Equal(original) {
		t.Fatalf("recovered %s, want original %s", recovered, original)
	}
	// 篡改 payload 后不得命中。
	if _, ok := RecoverLegacyPrecisionTime("alert", "a-1", "close", "u-1", map[string]any{"detail": "y"}, stored, "prev", legacyHash); ok {
		t.Fatal("tampered payload must not recover")
	}
	// 篡改 prev_hash 后不得命中。
	if _, ok := RecoverLegacyPrecisionTime("alert", "a-1", "close", "u-1", payload, stored, "tampered", legacyHash); ok {
		t.Fatal("tampered prev_hash must not recover")
	}
	// 空哈希直接未命中。
	if _, ok := RecoverLegacyPrecisionTime("alert", "a-1", "close", "u-1", payload, stored, "prev", ""); ok {
		t.Fatal("empty entry hash must not recover")
	}
	// 微秒对齐的 legacy 行（纳秒恰好为 0）：现行口径已自洽，恢复窗口同样命中（offset 0）。
	aligned := time.Date(2026, 12, 17, 10, 0, 0, 123456000, time.UTC)
	alignedHash := computeEntryHashExact("alert", "a-1", "close", "u-1", payload, aligned, "prev")
	if !VerifyChainLink("alert", "a-1", "close", "u-1", payload, aligned, "prev", alignedHash) {
		t.Fatal("micro-aligned legacy hash must verify under canonical rules")
	}
	if _, ok := RecoverLegacyPrecisionTime("alert", "a-1", "close", "u-1", payload, aligned, "prev", alignedHash); !ok {
		t.Fatal("micro-aligned legacy hash must also recover at offset 0")
	}
}

// 四舍五入语义覆盖：原始时间落在库内微秒 -500ns..-1ns 区间（驱动四舍五入而非截断时）同样可恢复。
func TestRecoverLegacyPrecisionTimeRoundingWindow(t *testing.T) {
	// 构造：原始纳秒 .123456700，驱动四舍五入到微秒 .123457 落库。
	original := time.Date(2026, 12, 17, 10, 0, 0, 123456700, time.UTC)
	stored := time.Date(2026, 12, 17, 10, 0, 0, 123457000, time.UTC)
	legacyHash := computeEntryHashExact("alert", "a-1", "close", "u-1", nil, original, "")
	recovered, ok := RecoverLegacyPrecisionTime("alert", "a-1", "close", "u-1", nil, stored, "", legacyHash)
	if !ok {
		t.Fatal("expected recovery hit for rounding-driver window")
	}
	if !recovered.Equal(original) {
		t.Fatalf("recovered %s, want %s", recovered, original)
	}
}
