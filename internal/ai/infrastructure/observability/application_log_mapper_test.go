package observability

import (
	"strings"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
)

func TestMapApplicationLogEntrySanitizes(t *testing.T) {
	entry := mapApplicationLogEntry(obsdomain.LogEntry{
		Timestamp: 1767223200,
		Level:     "ERROR",
		Service:   "jgcloud-usage",
		Message:   "dial tcp 10.51.12.34:5432: connection reset\n  at foo.bar(Foo.java:12)",
		TraceID:   "abc",
	})
	if strings.Contains(entry.BodySummary, "10.51.12.34") {
		t.Fatalf("ipv4 must be masked: %q", entry.BodySummary)
	}
	if !strings.Contains(entry.BodySummary, "10.51.12.0/24") {
		t.Fatalf("masked segment expected: %q", entry.BodySummary)
	}
	if entry.Severity != "ERROR" || entry.Service != "jgcloud-usage" || entry.TraceID != "abc" {
		t.Fatalf("fields dropped: %+v", entry)
	}
	if entry.Timestamp == "" {
		t.Fatal("timestamp must be formatted")
	}
}

func TestSanitizeApplicationLogBodyTruncates(t *testing.T) {
	long := strings.Repeat("x", 500)
	out := sanitizeApplicationLogBody(long)
	if len(out) != applicationLogBodyMaxLen {
		t.Fatalf("len = %d, want %d", len(out), applicationLogBodyMaxLen)
	}
}

func TestDeriveApplicationLogServiceCandidates(t *testing.T) {
	out := &aiapp.PostgresEvidenceResult{Sessions: []aiapp.PostgresSession{
		{AppName: "jgcloud-usage"},
		{AppName: "jgcloud-usage"},
		{AppName: ""},
		{AppName: "signoz-metadata"},
	}}
	got := deriveApplicationLogServiceCandidates(out)
	if len(got) != 2 || got[0] != "jgcloud-usage" || got[1] != "signoz-metadata" {
		t.Fatalf("candidates = %+v", got)
	}
}
