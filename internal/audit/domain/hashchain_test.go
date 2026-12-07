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
