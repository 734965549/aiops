package pglongtx

import (
	"strings"
	"testing"
)

func TestApplicationLogSearchHints(t *testing.T) {
	hints := ApplicationLogSearchHints()
	if hints.MinSeverity != "WARN" || hints.AnchorWindowSeconds != 120 || len(hints.Keywords) < 10 {
		t.Fatalf("hints: %+v", hints)
	}
	for _, keyword := range hints.Keywords {
		if keyword == "" || keyword != strings.TrimSpace(keyword) {
			t.Fatalf("keywords must be clean whitelist entries: %q", keyword)
		}
	}
	hints.Keywords[0] = "mutated"
	if ApplicationLogSearchHints().Keywords[0] == "mutated" {
		t.Fatalf("whitelist must not be shared between callers")
	}
}
