package application

import (
	"context"
	"strings"
	"testing"
)

func sessionEndTestSessions() []PostgresSession {
	return []PostgresSession{
		{SessionID: 1636385, SampleTime: "2026-12-09T15:46:00+00:00", SessionStatus: "idle in transaction", TransactionStartTime: "2026-12-09T15:45:50+00:00", TransactionExecutionTime: 600},
		{SessionID: 1638079, SampleTime: "2026-12-09T16:21:00+00:00", SessionStatus: "idle in transaction", TransactionStartTime: "2026-12-09T16:20:30+00:00", TransactionExecutionTime: 540},
	}
}

func TestFinalizeAttachesSessionEndEventsAndKeepsAnchors(t *testing.T) {
	store := &fakePostgresEvidenceStore{}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: sessionEndTestSessions(),
		DBLogEvidence: &PostgresDBLogEvidenceResult{
			Status: EvidenceStatusOK,
			ErrorLogs: []PostgresErrorLogEntry{
				{Time: "2026-12-09 15:58:01", Pid: 1636385, Level: "LOG", ErrorClass: "connection_issue", ContentSummary: "unexpected EOF on client connection with an open transaction"},
				{Time: "2026-12-09 16:30:00", Pid: 1638079, Level: "FATAL", ErrorClass: "connection_issue", ContentSummary: "terminating connection due to idle-in-transaction timeout"},
				{Time: "2026-12-09 16:31:00", Pid: 424242, Level: "FATAL", ContentSummary: "terminating connection due to administrator command"},
			},
			ErrorLogPIDParsed: 3,
		},
	}, 0)
	dbLog := out.DBLogEvidence
	if dbLog == nil || dbLog.Status != EvidenceStatusOK {
		t.Fatalf("db log must stay ok: %+v", dbLog)
	}
	if len(dbLog.SessionEndEvents) != 2 {
		t.Fatalf("only lifecycle top pids may receive end events: %+v", dbLog.SessionEndEvents)
	}
	classes := map[int32]string{}
	for _, event := range dbLog.SessionEndEvents {
		classes[event.PID] = event.EndClass
	}
	if classes[1636385] != "client_eof_open_tx" || classes[1638079] != "idle_in_tx_timeout" {
		t.Fatalf("unexpected end classes: %+v", classes)
	}
	if store.savedDBLog == nil || len(store.savedDBLog.SessionEndEvents) != 2 {
		t.Fatalf("persisted payload must carry session_end_events: %+v", store.savedDBLog)
	}
	index := buildEvidencePayloadIndex(&chatContextData{Postgres: out})
	if !evidenceAnchorValid(ChatEvidenceAnchor{EvidenceID: dbLog.EvidenceID, Pointer: "/session_end_events/1/end_class"}, map[string]struct{}{dbLog.EvidenceID: {}}, index) {
		t.Fatalf("session end pointer must resolve in payload index")
	}
	status, evidenceID, _ := postgresSessionEndCoverage(out)
	if status != EvidenceCoverageOK || evidenceID != dbLog.EvidenceID {
		t.Fatalf("coverage must be ok with events: %s %s", status, evidenceID)
	}
}

func TestSessionEndCoverageDistinguishesMissingReasons(t *testing.T) {
	cases := []struct {
		name       string
		dbLog      *PostgresDBLogEvidenceResult
		wantStatus string
		wantReason string
	}{
		{"not collected", nil, EvidenceCoverageOptional, "not collected"},
		{"unavailable", &PostgresDBLogEvidenceResult{Status: EvidenceStatusError, Reason: "rds timeout"}, EvidenceCoverageOptional, "rds timeout"},
		{"pid unparsed", &PostgresDBLogEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-l", ErrorLogPIDUnparsed: 12}, EvidenceCoveragePartial, "error_log_pid_unparsed"},
		{"truncated none", &PostgresDBLogEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-l", ErrorLogPIDParsed: 3, Truncated: true}, EvidenceCoverageOptional, "truncated"},
		{"none in window", &PostgresDBLogEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-l", ErrorLogPIDParsed: 3}, EvidenceCoverageOptional, "in window"},
	}
	for _, tc := range cases {
		status, _, reason := postgresSessionEndCoverage(&PostgresEvidenceResult{DBLogEvidence: tc.dbLog})
		if status != tc.wantStatus || !strings.Contains(reason, tc.wantReason) {
			t.Errorf("%s: got (%s,%q) want (%s, contains %q)", tc.name, status, reason, tc.wantStatus, tc.wantReason)
		}
	}
}

func TestCapPostgresDBLogEvidenceBytesDropsNoiseBeforeSignals(t *testing.T) {
	logs := []PostgresErrorLogEntry{}
	for i := 0; i < 40; i++ {
		logs = append(logs, PostgresErrorLogEntry{Level: "LOG", ErrorClass: "other", ContentSummary: strings.Repeat("n", 120)})
	}
	logs = append(logs,
		PostgresErrorLogEntry{Level: "FATAL", Pid: 77, ErrorClass: "connection_issue", ContentSummary: "terminating connection due to idle-in-transaction timeout"},
		PostgresErrorLogEntry{Level: "ERROR", ErrorClass: "deadlock_detected", ContentSummary: "deadlock detected"},
	)
	events := []PostgresSessionEndEvent{{PID: 77, EndClass: "idle_in_tx_timeout"}}
	capped, err := capPostgresDBLogEvidenceBytes(&PostgresDBLogEvidenceResult{Status: EvidenceStatusOK, ErrorLogs: logs, SessionEndEvents: events}, 1500)
	if err != nil {
		t.Fatalf("cap: %v", err)
	}
	if !capped.Truncated || len(capped.ErrorLogs) >= len(logs) {
		t.Fatalf("expected truncation: %d/%d", len(capped.ErrorLogs), len(logs))
	}
	var sawPID, sawDeadlock bool
	for _, entry := range capped.ErrorLogs {
		sawPID = sawPID || entry.Pid == 77
		sawDeadlock = sawDeadlock || entry.ErrorClass == "deadlock_detected"
	}
	if !sawPID || !sawDeadlock {
		t.Fatalf("classified/pid entries must outlive noise: pid=%v deadlock=%v", sawPID, sawDeadlock)
	}
	if len(capped.SessionEndEvents) != 1 {
		t.Fatalf("session end events must always be kept: %+v", capped.SessionEndEvents)
	}
}
