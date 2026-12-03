package pglongtx

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/evidence"
)

// 移植自旧引擎应用层单测的行为 oracle（迁移保真验证）：
// 原 postgres_db_log_evidence_test/postgres_evidence_finalizer_test/
// postgres_inference_test 中对 legacy 构建器的直接断言，随实现迁入场景包。

func TestDBLogFactsCiteEvidence(t *testing.T) {
	facts := dbLogFacts(&evidence.PostgresDBLogEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-dblog",
		SlowLogs: []evidence.PostgresSlowLogEntry{{
			Type: "UPDATE", Count: "3", Time: "120.5", LockTime: "30.1",
			SQLSummary: "UPDATE orders SET status = ?", DatabaseName: "orders", StartTime: "2023-11-14 22:00:00",
		}},
		ErrorLogs: []evidence.PostgresErrorLogEntry{{
			Level: "ERROR", ErrorClass: "deadlock_detected", ContentSummary: "deadlock detected", Time: "2023-11-14 22:01:00",
		}},
	})
	if len(facts) != 2 {
		t.Fatalf("expected slow + error facts: %+v", facts)
	}
	for _, fact := range facts {
		if len(fact.EvidenceIDs) != 1 || fact.EvidenceIDs[0] != "ev-dblog" {
			t.Fatalf("fact must cite db log evidence id: %+v", fact)
		}
	}
	if !strings.HasPrefix(facts[0].Pointer, "/slow_logs/") || !strings.HasPrefix(facts[1].Pointer, "/error_logs/") {
		t.Fatalf("pointers must address snapshot entries: %+v", facts)
	}
	if !strings.Contains(facts[1].Statement, "deadlock_detected") {
		t.Fatalf("error class must appear in fact: %q", facts[1].Statement)
	}
}

func TestDBLogFactsRequirePersistedEvidence(t *testing.T) {
	if facts := dbLogFacts(&evidence.PostgresDBLogEvidenceResult{
		Status: evidence.EvidenceStatusError, SlowLogs: []evidence.PostgresSlowLogEntry{{Type: "SELECT"}},
	}); facts != nil {
		t.Fatalf("unpersisted evidence must not produce facts: %+v", facts)
	}
	if facts := dbLogFacts(nil); facts != nil {
		t.Fatalf("nil evidence must not produce facts")
	}
}

func TestAppLogFactsPreferErrorEntries(t *testing.T) {
	facts := appLogFacts(&evidence.ApplicationLogEvidenceResult{
		Status:     evidence.EvidenceStatusOK,
		EvidenceID: "ev-app",
		Entries: []evidence.ApplicationLogEntry{
			{Service: "svc", Severity: "INFO", BodySummary: "noise"},
			{Service: "svc", Severity: "ERROR", BodySummary: "connection reset", Timestamp: "2026-12-01T06:00:00Z"},
		},
	})
	if len(facts) == 0 || len(facts[0].EvidenceIDs) != 1 || facts[0].EvidenceIDs[0] != "ev-app" {
		t.Fatalf("facts malformed: %+v", facts)
	}
	if facts[0].Pointer != "/entries/1" {
		t.Fatalf("error entry must be preferred: %+v", facts[0])
	}
	if len(facts) > 3 {
		t.Fatalf("facts must be capped: %+v", facts)
	}
}

func TestSessionFactTrustQualifiedAppName(t *testing.T) {
	fact := sessionFactStatement(evidence.PostgresSession{SessionID: 7, SessionStatus: "idle in transaction", AppName: "payment-worker"})
	if !strings.Contains(fact, "application_name 自报为 payment-worker") {
		t.Fatalf("session fact must trust-qualify app name: %q", fact)
	}
	if strings.Contains(fact, "应用 payment-worker") {
		t.Fatalf("session fact must not assert verified identity: %q", fact)
	}
}
