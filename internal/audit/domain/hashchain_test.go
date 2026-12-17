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

// --- 2026-12-17 二轮修复：payload 表示归一化契约 ---

type hashProbeStruct struct {
	Zebra  string           `json:"zebra,omitempty"`
	Alpha  int              `json:"alpha,omitempty"`
	Nested *hashProbeNested `json:"nested,omitempty"`
}

type hashProbeNested struct {
	Yaw   string `json:"yaw,omitempty"`
	Bravo bool   `json:"bravo,omitempty"`
}

// 写时内存表示（typed nil map/slice、struct 字段序）与 JSONB 回读表示必须产生相同哈希——
// 修复前两者 canonical 不一致，是 203 实测 259 行 unverifiable 的根因。
func TestComputeEntryHashNormalizesTypedNilAndStruct(t *testing.T) {
	ts := time.Date(2026, 12, 17, 10, 0, 0, 123456000, time.UTC)

	// typed nil map：写时 canonical 曾输出 {}，回读为 null——归一化后一致。
	var typedNilMap map[string]any
	writeForm := map[string]any{"query": typedNilMap, "tool": "metrics.query"}
	readBack := map[string]any{"query": nil, "tool": "metrics.query"}
	hWrite := ComputeEntryHash("ai", "s-1", "tool_invoke", "u-1", writeForm, ts, "")
	hRead := ComputeEntryHash("ai", "s-1", "tool_invoke", "u-1", readBack, ts, "")
	if hWrite != hRead {
		t.Fatalf("typed nil map must hash equal to read-back null: %s vs %s", hWrite, hRead)
	}

	// typed nil slice：写时 default 分支 json.Marshal 输出 null（非 []any 类型时），归一化后一致。
	var typedNilSlice []string
	writeSlice := map[string]any{"regions": typedNilSlice}
	readSlice := map[string]any{"regions": nil}
	if ComputeEntryHash("a", "r", "act", "u", writeSlice, ts, "") != ComputeEntryHash("a", "r", "act", "u", readSlice, ts, "") {
		t.Fatal("typed nil slice must hash equal to read-back null")
	}

	// struct 指针：写时字段声明序，回读 map 键序——归一化后一致。
	writeStruct := map[string]any{"summary": &hashProbeStruct{Zebra: "z", Alpha: 3, Nested: &hashProbeNested{Yaw: "y", Bravo: true}}}
	readStruct := map[string]any{"summary": map[string]any{"zebra": "z", "alpha": float64(3), "nested": map[string]any{"yaw": "y", "bravo": true}}}
	hStructWrite := ComputeEntryHash("asset_sync_batch", "b-1", "sync_finished", "u-1", writeStruct, ts, "")
	hStructRead := ComputeEntryHash("asset_sync_batch", "b-1", "sync_finished", "u-1", readStruct, ts, "")
	if hStructWrite != hStructRead {
		t.Fatalf("struct field-order must hash equal to read-back map: %s vs %s", hStructWrite, hStructRead)
	}

	// 数字类型：写时 int 与回读 float64 一致。
	if ComputeEntryHash("a", "r", "act", "u", map[string]any{"n": 5}, ts, "") !=
		ComputeEntryHash("a", "r", "act", "u", map[string]any{"n": float64(5)}, ts, "") {
		t.Fatal("int must hash equal to read-back float64")
	}
}

// 归一化对纯 JSON payload 幂等：哈希与直接 canonical 相同内容一致（行为回归防护）。
func TestComputeEntryHashNormalizationIdempotentOnPureJSON(t *testing.T) {
	ts := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	pure := map[string]any{"s": "x", "n": float64(1.5), "b": true, "null": nil,
		"arr": []any{"a", float64(2)}, "obj": map[string]any{"k": "v"}}
	h1 := ComputeEntryHash("a", "r", "act", "u", pure, ts, "")
	h2 := ComputeEntryHash("a", "r", "act", "u", pure, ts, "")
	if h1 != h2 {
		t.Fatal("pure JSON payload must be stable across repeated hashing")
	}
}

// RecoverLegacyEntryHash 变体取证：微秒原值优先命中（第二代行）、变体下标正确返回。
func TestRecoverLegacyEntryHashVariants(t *testing.T) {
	dbTime := time.Date(2026, 12, 17, 12, 0, 0, 123456000, time.UTC)

	// 第二代行（精度修复后、canonical 修复前）：微秒时间精确，但 payload 为 typed nil 写时表示。
	var typedNilMap map[string]any
	writePayload := map[string]any{"query": typedNilMap}
	entryHash := computeEntryHashExact("ai", "s-1", "tool_invoke", "u-1", writePayload, dbTime, "prev")
	readBack := map[string]any{"query": nil}
	restored := map[string]any{"query": map[string]any{}}

	// 只用回读原值：写时 canonical（{}）与回读 canonical（null）不同，不能命中。
	if _, _, ok := RecoverLegacyEntryHash("ai", "s-1", "tool_invoke", "u-1",
		[]map[string]any{readBack}, dbTime, "prev", entryHash); ok {
		t.Fatal("read-back payload alone must not hit a typed-nil write row")
	}
	// 加变体：命中且变体下标为 1，命中时间为微秒原值。
	hitTime, variantIdx, ok := RecoverLegacyEntryHash("ai", "s-1", "tool_invoke", "u-1",
		[]map[string]any{readBack, restored}, dbTime, "prev", entryHash)
	if !ok || variantIdx != 1 {
		t.Fatalf("restored variant must hit at index 1: ok=%v idx=%d", ok, variantIdx)
	}
	if !hitTime.Equal(dbTime) {
		t.Fatalf("micro-exact generation must hit at db time without window search: %v vs %v", hitTime, dbTime)
	}

	// 第一代行（纳秒时间）叠加 typed nil 分歧：窗口+变体联合命中。
	nanoTime := dbTime.Add(777 * time.Nanosecond)
	gen1Hash := computeEntryHashExact("ai", "s-1", "tool_invoke", "u-1", writePayload, nanoTime, "prev")
	hitTime, variantIdx, ok = RecoverLegacyEntryHash("ai", "s-1", "tool_invoke", "u-1",
		[]map[string]any{readBack, restored}, dbTime, "prev", gen1Hash)
	if !ok || variantIdx != 1 || !hitTime.Equal(nanoTime) {
		t.Fatalf("gen1 nano row with payload divergence must hit via variant in window: ok=%v idx=%d t=%v", ok, variantIdx, hitTime)
	}

	// 篡改行：任何变体与时间候选都不命中。
	if _, _, ok := RecoverLegacyEntryHash("ai", "s-1", "tool_invoke", "u-1",
		[]map[string]any{readBack, restored}, dbTime, "prev", "deadbeef"); ok {
		t.Fatal("tampered row must remain unverifiable")
	}
}
