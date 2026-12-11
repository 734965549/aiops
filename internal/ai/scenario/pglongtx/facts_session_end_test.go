package pglongtx

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func sessionEndActivity() *evidence.PostgresEvidenceResult {
	activity := activityFixture()
	activity.DBLogEvidence.SessionEndEvents = []evidence.PostgresSessionEndEvent{
		{PID: 1636385, EndClass: evidence.SessionEndClientEOFOpenTx, Time: "2026-12-09 15:58:01", SessionDurationSeconds: 721},
		{PID: 1638079, EndClass: evidence.SessionEndIdleInTxTimeout, Time: "2026-12-09 16:30:00"},
		{PID: 1638712, EndClass: evidence.SessionEndUnknown, Time: "2026-12-09 16:31:00", Summary: "connection to client lost"},
		{PID: 5, EndClass: evidence.SessionEndAdminTerminate},
	}
	return activity
}

func TestDeriveFactsSessionEndEvents(t *testing.T) {
	facts := New().DeriveFacts([]engine.Evidence{{EvidenceID: "ev-pg-1", Type: "postgres_activity", Status: "ok", Payload: sessionEndActivity()}})
	var ends []engine.Fact
	for _, fact := range facts {
		if fact.Kind == "postgres_session_end" {
			ends = append(ends, fact)
		}
	}
	if len(ends) != maxSessionEndFacts {
		t.Fatalf("session end facts must be capped at %d: %+v", maxSessionEndFacts, ends)
	}
	if ends[0].Pointer != "/session_end_events/0" || ends[0].EvidenceIDs[0] != "ev-dblog-1" {
		t.Fatalf("anchor must point at the db log snapshot event: %+v", ends[0])
	}
	if !strings.Contains(ends[0].Statement, "会话 1636385") || !strings.Contains(ends[0].Statement, "事务未结束时断开连接") || !strings.Contains(ends[0].Statement, "会话时长 721 秒") {
		t.Fatalf("statement wording: %s", ends[0].Statement)
	}
	if !strings.Contains(ends[2].Statement, "无法归类") || !strings.Contains(ends[2].Statement, "connection to client lost") {
		t.Fatalf("unknown class must be explained with its sanitized summary: %s", ends[2].Statement)
	}
	for _, fact := range ends {
		if !strings.Contains(fact.Statement, "不确认应用侧原因") {
			t.Fatalf("fact must not claim an application cause: %s", fact.Statement)
		}
	}
}

func TestDeriveFactsSessionEndSkippedWithoutOKDBLog(t *testing.T) {
	activity := sessionEndActivity()
	activity.DBLogEvidence.Status = evidence.EvidenceStatusError
	facts := New().DeriveFacts([]engine.Evidence{{EvidenceID: "ev-pg-1", Type: "postgres_activity", Status: "ok", Payload: activity}})
	for _, fact := range facts {
		if fact.Kind == "postgres_session_end" {
			t.Fatalf("failed db log must not yield end facts: %+v", fact)
		}
	}
}

func TestPrioritizedErrorLogIndexesPrefersClassifiedEntries(t *testing.T) {
	entries := []evidence.PostgresErrorLogEntry{
		{ErrorClass: "other"}, {ErrorClass: ""}, {ErrorClass: "deadlock_detected"}, {ErrorClass: "other"}, {ErrorClass: "connection_issue"}, {ErrorClass: "autovacuum"}, {ErrorClass: "lock_timeout"},
	}
	got := prioritizedErrorLogIndexes(entries, 3)
	if len(got) != 3 || got[0] != 2 || got[1] != 4 || got[2] != 5 {
		t.Fatalf("classified entries first, in original order: %v", got)
	}
	filler := prioritizedErrorLogIndexes([]evidence.PostgresErrorLogEntry{{ErrorClass: "other"}, {ErrorClass: "deadlock_detected"}}, 3)
	if len(filler) != 2 || filler[0] != 0 || filler[1] != 1 {
		t.Fatalf("unclassified entries must backfill in order: %v", filler)
	}
}
