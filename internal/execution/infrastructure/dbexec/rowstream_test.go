package dbexec

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEncodeRowProtocolShape(t *testing.T) {
	enc := NewRowEncoder(PlanColumns([]string{"id", "name"}, []string{"INT8", "TEXT"}))
	header, err := enc.EncodeColumns()
	if err != nil {
		t.Fatalf("columns: %v", err)
	}
	var h struct {
		Type  string   `json:"type"`
		Names []string `json:"names"`
	}
	if err := json.Unmarshal([]byte(header), &h); err != nil {
		t.Fatalf("header json: %v", err)
	}
	if h.Type != "columns" || len(h.Names) != 2 || h.Names[0] != "id" {
		t.Fatalf("header shape: %+v", h)
	}

	line, cont, err := enc.EncodeRow([]any{int64(7), "web-01"})
	if err != nil || !cont {
		t.Fatalf("row: %v cont=%v", err, cont)
	}
	var r struct {
		Type   string   `json:"type"`
		Values []string `json:"values"`
	}
	if err := json.Unmarshal([]byte(line), &r); err != nil {
		t.Fatalf("row json: %v", err)
	}
	if r.Type != "row" || r.Values[0] != "7" || r.Values[1] != "web-01" {
		t.Fatalf("row shape: %+v", r)
	}
}

func TestEncodeRowAppliesMasking(t *testing.T) {
	enc := NewRowEncoder(PlanColumns([]string{"password"}, []string{"TEXT"}))
	line, _, err := enc.EncodeRow([]any{"super-secret"})
	if err != nil {
		t.Fatalf("row: %v", err)
	}
	if strings.Contains(line, "super-secret") {
		t.Fatalf("masked value leaked: %q", line)
	}
	if !strings.Contains(line, "****") {
		t.Fatalf("mask marker missing: %q", line)
	}
}

func TestEncodeRowRowLimitTruncation(t *testing.T) {
	enc := NewRowEncoder(PlanColumns([]string{"v"}, []string{"TEXT"}))
	for i := 0; i < MaxRows; i++ {
		_, cont, err := enc.EncodeRow([]any{"x"})
		if err != nil {
			t.Fatalf("row %d: %v", i, err)
		}
		if !cont {
			t.Fatalf("row %d within limit must continue", i)
		}
	}
	line, cont, err := enc.EncodeRow([]any{"x"})
	if err != nil {
		t.Fatalf("over-limit row: %v", err)
	}
	if cont || line != "" {
		t.Fatalf("row beyond limit must stop emission")
	}
	if !enc.Truncated() {
		t.Fatal("truncation must be flagged")
	}
	summary := enc.Summary()
	if !strings.Contains(summary, `"truncated":true`) || !strings.Contains(summary, "row limit") {
		t.Fatalf("summary must state truncation honestly: %q", summary)
	}
}

func TestEncodeRowSingleValueTruncation(t *testing.T) {
	enc := NewRowEncoder(PlanColumns([]string{"v"}, []string{"TEXT"}))
	big := strings.Repeat("a", MaxValueBytes+100)
	line, cont, err := enc.EncodeRow([]any{big})
	if err != nil || !cont {
		t.Fatalf("single oversized value must not stop stream: %v", err)
	}
	// JSON 转义层（< → <）使原始字符串断言失真——解码后语义断言。
	var r struct {
		Values []string `json:"values"`
	}
	if err := json.Unmarshal([]byte(line), &r); err != nil {
		t.Fatalf("row json: %v", err)
	}
	if !strings.HasSuffix(r.Values[0], truncatedMarker) {
		t.Fatalf("truncation marker missing in decoded value")
	}
	if len(r.Values[0]) != MaxValueBytes {
		t.Fatalf("truncated value len = %d want %d", len(r.Values[0]), MaxValueBytes)
	}
	if strings.Contains(line, big) {
		t.Fatalf("oversized value must be truncated")
	}
}

func TestEncodeRowByteBudgetTruncation(t *testing.T) {
	enc := NewRowEncoder(PlanColumns([]string{"v"}, []string{"TEXT"}))
	// 单值在 4KB 内，但累计行数把总字节推过 256KB。
	val := strings.Repeat("b", MaxValueBytes-200)
	stopped := false
	for i := 0; i < MaxRows; i++ {
		_, cont, err := enc.EncodeRow([]any{val})
		if err != nil {
			t.Fatalf("row %d: %v", i, err)
		}
		if !cont {
			stopped = true
			break
		}
	}
	if !stopped {
		t.Fatal("byte budget must stop emission before row limit")
	}
	if !enc.Truncated() {
		t.Fatal("truncation must be flagged")
	}
}

func TestSummaryNotTruncatedWhenComplete(t *testing.T) {
	enc := NewRowEncoder(PlanColumns([]string{"v"}, []string{"TEXT"}))
	if _, _, err := enc.EncodeRow([]any{"x"}); err != nil {
		t.Fatalf("row: %v", err)
	}
	summary := enc.Summary()
	if !strings.Contains(summary, `"truncated":false`) || !strings.Contains(summary, `"rows":1`) {
		t.Fatalf("summary: %q", summary)
	}
}
