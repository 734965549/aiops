package evidence

import (
	"testing"
	"time"
)

func TestBuildPostgresSessionLifecyclesAggregatesByPID(t *testing.T) {
	rounds := []PostgresSessionRound{
		{RoundID: "round-1", Source: "metric_breach_window", WindowStart: 1700000000, WindowEnd: 1700001000},
		{RoundID: "round-2", Source: "metric_breach_window", WindowStart: 1700002000, WindowEnd: 1700003000},
	}
	rows := []PostgresSession{
		{SessionID: 102, SampleTime: "2023-11-14 22:20:00", SessionStatus: "active", TransactionExecutionTime: 500, QueryID: "q-new", SQLSummary: "UPDATE t SET a = ?"},
		{SessionID: 101, SampleTime: "2023-11-14 22:15:00", SessionStatus: "active", TransactionExecutionTime: 700, QueryID: "q-old", SQLSummary: "SELECT * FROM t"},
		{SessionID: 102, SampleTime: "2023-11-14 22:10:00", SessionStatus: "active", TransactionExecutionTime: 100, QueryID: "q-old", SQLSummary: "SELECT * FROM t"},
		{SessionID: 102, SampleTime: "2023-11-14 22:11:00", SessionStatus: "active", TransactionExecutionTime: 160, QueryID: "q-old", SQLSummary: "SELECT * FROM t"},
	}
	lifecycles, outRounds := BuildPostgresSessionLifecycles(rows, rounds)
	if len(lifecycles) != 2 {
		t.Fatalf("lifecycles=%+v", lifecycles)
	}
	var l102 *PostgresSessionLifecycle
	for i := range lifecycles {
		if lifecycles[i].SessionID == 102 {
			l102 = &lifecycles[i]
		}
	}
	if l102 == nil || l102.SampleCount != 3 || l102.MaxTransactionExecutionTime != 500 {
		t.Fatalf("pid 102 lifecycle wrong: %+v", l102)
	}
	if l102.FirstSample.QueryID != "q-old" || l102.LastSample.QueryID != "q-new" {
		t.Fatalf("first/last samples not preserved: %+v", l102)
	}
	if len(l102.QueryIDs) != 2 || len(l102.StateTransitions) != 2 {
		t.Fatalf("dedup/compressed sequences wrong: %+v", l102)
	}
	if len(l102.RoundIDs) != 1 || l102.RoundIDs[0] != "round-1" {
		t.Fatalf("round ids wrong: %+v", l102.RoundIDs)
	}
	if outRounds[0].LifecycleCount != 2 || outRounds[1].LifecycleCount != 0 {
		t.Fatalf("round counts wrong: %+v", outRounds)
	}
}

func TestBuildPostgresSessionLifecyclesSeparatesRoundsAndSortsByPriority(t *testing.T) {
	rounds := []PostgresSessionRound{
		{RoundID: "round-1", Source: "metric_breach_window", WindowStart: 1700000000, WindowEnd: 1700001000},
		{RoundID: "round-2", Source: "metric_breach_window", WindowStart: 1700001500, WindowEnd: 1700003000},
	}
	rows := []PostgresSession{
		{SessionID: 1, SampleTime: "2023-11-14 22:20:00", TransactionExecutionTime: 10},
		{SessionID: 2, SampleTime: "2023-11-14 22:40:00", TransactionExecutionTime: 20},
		{SessionID: 3, SampleTime: "2023-11-14 22:41:00", TransactionExecutionTime: 30, WaitEventType: "Lock"},
	}
	lifecycles, outRounds := BuildPostgresSessionLifecycles(rows, rounds)
	if len(lifecycles) != 3 || lifecycles[0].SessionID != 3 {
		t.Fatalf("lock lifecycle must be prioritized: %+v", lifecycles)
	}
	if outRounds[0].LifecycleCount != 1 || outRounds[1].LifecycleCount != 2 {
		t.Fatalf("round counts wrong: %+v", outRounds)
	}
	if lifecycles[0].RoundIDs[0] != "round-2" || !lifecycles[0].HasLockWaitSignal {
		t.Fatalf("round/lock metadata wrong: %+v", lifecycles[0])
	}
}

func TestPostgresEvidenceAccessorsFallbackAcrossSchemaVersions(t *testing.T) {
	v1 := &PostgresEvidenceResult{Sessions: []PostgresSession{{SessionID: 1}}}
	if got := v1.AnalysisSessions(); len(got) != 1 || got[0].SessionID != 1 {
		t.Fatalf("v1 fallback wrong: %+v", got)
	}
	v2 := &PostgresEvidenceResult{
		SessionLifecycles: []PostgresSessionLifecycle{{SessionID: 2, LastSample: PostgresSession{SessionID: 2, SessionStatus: "active"}}},
		TopSQLEvidence:    &PostgresTopSQLEvidenceResult{TopSQL: []PostgresTopSQL{{QueryID: "q-1"}}},
		WaitEventEvidence: &PostgresWaitEventEvidenceResult{WaitEvents: []PostgresWaitEvent{{WaitEventType: "Lock"}}},
	}
	if got := v2.AnalysisSessions(); len(got) != 1 || got[0].SessionID != 2 || got[0].SessionStatus != "active" {
		t.Fatalf("v2 latest sample view wrong: %+v", got)
	}
	if len(v2.TopSQLEntries()) != 1 || len(v2.WaitEventEntries()) != 1 {
		t.Fatalf("dimension accessors wrong: %+v", v2)
	}
}

func TestClassificationOccurrencesPreserveTransactionThatEndsInsideWindow(t *testing.T) {
	rows := []PostgresSession{
		{SessionID: 42, SampleTime: "2023-11-14 22:10:00", SessionStatus: "idle"},
		{SessionID: 42, SampleTime: "2023-11-14 22:11:00", SessionStatus: "active", TransactionExecutionTime: 100, QueryID: "q-tx"},
		{SessionID: 42, SampleTime: "2023-11-14 22:12:00", SessionStatus: "active", TransactionExecutionTime: 300, QueryID: "q-tx"},
		{SessionID: 42, SampleTime: "2023-11-14 22:13:00", SessionStatus: "idle"},
	}
	lifecycles, _ := BuildPostgresSessionLifecycles(rows, nil)
	if len(lifecycles) != 1 {
		t.Fatalf("lifecycles=%+v", lifecycles)
	}
	occurrences := (&PostgresEvidenceResult{SessionLifecycles: lifecycles}).ClassificationOccurrences()
	if len(occurrences) != 1 {
		t.Fatalf("occurrences=%+v", occurrences)
	}
	occurrence := occurrences[0]
	if occurrence.Session.SessionStatus != "active" || occurrence.Session.TransactionExecutionTime != 300 || occurrence.Session.QueryID != "q-tx" {
		t.Fatalf("transaction state hidden by non-transaction first/last samples: %+v", occurrence)
	}
	if occurrence.PointerBase != "/session_lifecycles/0/state_transitions/1" {
		t.Fatalf("occurrence must point at the compressed transition supporting classification: %s", occurrence.PointerBase)
	}
}

func TestBuildPostgresSessionLifecyclesAssignsRoundByTransactionOverlap(t *testing.T) {
	rows := []PostgresSession{
		{SessionID: 7, SampleTime: "2023-11-14 22:00:00", TransactionStartTime: "2023-11-14 21:55:00", TransactionExecutionTime: 300},
		{SessionID: 7, SampleTime: "2023-11-14 22:40:00", TransactionStartTime: "2023-11-14 21:55:00", TransactionExecutionTime: 2700},
	}
	start, _ := time.ParseInLocation("2006-01-02 15:04:05", "2023-11-14 22:05:00", time.UTC)
	end, _ := time.ParseInLocation("2006-01-02 15:04:05", "2023-11-14 22:30:00", time.UTC)
	lifecycles, rounds := BuildPostgresSessionLifecycles(rows, []PostgresSessionRound{{RoundID: "round-1", WindowStart: start.Unix(), WindowEnd: end.Unix()}})
	if len(lifecycles) != 1 || len(lifecycles[0].RoundIDs) != 1 || lifecycles[0].RoundIDs[0] != "round-1" {
		t.Fatalf("transaction overlap must assign round even without in-round sample: %+v", lifecycles)
	}
	if rounds[0].LifecycleCount != 1 || rounds[0].RetainedLifecycleCount != 1 {
		t.Fatalf("round counts must include transaction-overlap lifecycle: %+v", rounds)
	}
}

func TestClassificationOccurrencesPreferentiallySelectsProvenLockAndDirectStates(t *testing.T) {
	rows := []PostgresSession{
		{SessionID: 42, SampleTime: "2023-11-14 22:10:00", SessionStatus: "active", TransactionExecutionTime: 900},
		{SessionID: 42, SampleTime: "2023-11-14 22:11:00", SessionStatus: "active", WaitEventType: "Lock", TransactionExecutionTime: 100},
	}
	lifecycles, _ := BuildPostgresSessionLifecycles(rows, nil)
	activity := &PostgresEvidenceResult{SessionLifecycles: lifecycles}
	occurrence := activity.ClassificationOccurrences()[0]
	if occurrence.Session.WaitEventType == "Lock" {
		t.Fatalf("unproven lock signal must not hide direct active evidence: %+v", occurrence)
	}

	rows[1].BlockedProcessID = "7"
	lifecycles, _ = BuildPostgresSessionLifecycles(rows, nil)
	activity = &PostgresEvidenceResult{
		SessionLifecycles: lifecycles,
		LockEvidence: &PostgresLockEvidenceResult{
			Status: EvidenceStatusOK, EvidenceID: "ev-lock-1",
			Edges: []PostgresLockEdge{{Blocked: PostgresLockParty{PID: 42}, Blocking: PostgresLockParty{PID: 7}}},
		},
	}
	occurrence = activity.ClassificationOccurrences()[0]
	if occurrence.Session.WaitEventType != "Lock" {
		t.Fatalf("proven lock transition must outrank longer non-lock transition: %+v", occurrence)
	}
}
