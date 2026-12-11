package pglongtx

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func activityFixture() *evidence.PostgresEvidenceResult {
	return &evidence.PostgresEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-pg-1",
		Sessions: []evidence.PostgresSession{{
			SessionID: 10231, DatabaseName: "orders", SessionStatus: "idle in transaction",
			TransactionExecutionTime: 4500, AppName: "jgcloud-usage",
			SQLOperation: "UPDATE", SQLSummary: "UPDATE orders SET ...", QueryID: "q-1",
			SampleTime: "2026-12-03 14:20:00",
		}},
		LockEvidence: &evidence.PostgresLockEvidenceResult{
			Status: evidence.EvidenceStatusOK, EvidenceID: "ev-lock-1",
			Edges: []evidence.PostgresLockEdge{{
				Blocked:  evidence.PostgresLockParty{PID: 10231, Captured: true},
				Blocking: evidence.PostgresLockParty{PID: 10233, Captured: false},
			}},
		},
		DBLogEvidence: &evidence.PostgresDBLogEvidenceResult{
			Status: evidence.EvidenceStatusOK, EvidenceID: "ev-dblog-1",
			ErrorLogs: []evidence.PostgresErrorLogEntry{{Level: "ERROR", ErrorClass: "deadlock", ContentSummary: "deadlock detected", Time: "14:19"}},
		},
		ApplicationLogEvidence: &evidence.ApplicationLogEvidenceResult{
			Status: evidence.EvidenceStatusOK, EvidenceID: "ev-applog-1",
			Entries: []evidence.ApplicationLogEntry{{Service: "jgcloud-usage", Severity: "ERROR", BodySummary: "tx timeout", Timestamp: "14:18"}},
		},
	}
}

func TestDeriveFactsSessionSelfReportWording(t *testing.T) {
	facts := New().DeriveFacts([]engine.Evidence{{
		EvidenceID: "ev-pg-1", Type: "postgres_activity", Status: "ok", Payload: activityFixture(),
	}})
	if len(facts) == 0 {
		t.Fatal("must derive facts from activity payload")
	}
	var sessionFact *engine.Fact
	for i := range facts {
		if facts[i].Kind == "postgres_session" {
			sessionFact = &facts[i]
			break
		}
	}
	if sessionFact == nil {
		t.Fatalf("session fact missing: %+v", facts)
	}
	if !strings.Contains(sessionFact.Statement, "application_name 自报为 jgcloud-usage") {
		t.Fatalf("self-report wording must be preserved: %s", sessionFact.Statement)
	}
	if sessionFact.Pointer != "/sessions/0" || len(sessionFact.EvidenceIDs) != 1 {
		t.Fatalf("fact anchoring wrong: %+v", sessionFact)
	}
}

func TestDeriveFactsUsesDiagnosticTransitionForTransactionEndedInsideWindow(t *testing.T) {
	rows := []evidence.PostgresSession{
		{SessionID: 42, SampleTime: "2023-11-14 22:10:00", SessionStatus: "idle"},
		{SessionID: 42, SampleTime: "2023-11-14 22:12:00", SessionStatus: "active", TransactionExecutionTime: 300, QueryID: "q-tx"},
		{SessionID: 42, SampleTime: "2023-11-14 22:13:00", SessionStatus: "idle"},
	}
	lifecycles, _ := evidence.BuildPostgresSessionLifecycles(rows, nil)
	activity := &evidence.PostgresEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-pg-1", SessionLifecycles: lifecycles,
	}
	facts := New().DeriveFacts([]engine.Evidence{{EvidenceID: "ev-pg-1", Type: "postgres_activity", Status: "ok", Payload: activity}})
	if len(facts) == 0 {
		t.Fatal("session fact missing")
	}
	fact := facts[0]
	if !strings.Contains(fact.Statement, "状态 active") || !strings.Contains(fact.Statement, "事务持续 300 秒") {
		t.Fatalf("fact must use the diagnostic transaction transition rather than idle last sample: %+v", fact)
	}
	if fact.Pointer != "/session_lifecycles/0/state_transitions/1" {
		t.Fatalf("fact pointer must anchor the transition evidence: %+v", fact)
	}
}

func TestDeriveFactsCoversLockAndLogs(t *testing.T) {
	facts := New().DeriveFacts([]engine.Evidence{{
		EvidenceID: "ev-pg-1", Type: "postgres_activity", Status: "ok", Payload: activityFixture(),
	}})
	kinds := map[string]bool{}
	for _, f := range facts {
		kinds[f.Kind] = true
	}
	for _, want := range []string{"postgres_session", "postgres_lock", "postgres_error_log", "application_log"} {
		if !kinds[want] {
			t.Fatalf("kind %s missing in %+v", want, kinds)
		}
	}
}

func TestDeriveFactsSkipsNonOK(t *testing.T) {
	broken := activityFixture()
	broken.Status = evidence.EvidenceStatusError
	facts := New().DeriveFacts([]engine.Evidence{{
		EvidenceID: "ev-pg-1", Type: "postgres_activity", Status: "ok", Payload: broken,
	}})
	if len(facts) != 0 {
		t.Fatalf("non-ok payload must derive nothing: %+v", facts)
	}
	// 信封状态非 ok 同样跳过。
	facts2 := New().DeriveFacts([]engine.Evidence{{
		EvidenceID: "ev-pg-1", Type: "postgres_activity", Status: "error", Payload: activityFixture(),
	}})
	if len(facts2) != 0 {
		t.Fatalf("non-ok envelope must derive nothing: %+v", facts2)
	}
}
