package application

import (
	"strings"
	"testing"
)

func TestIdleSessionTimeoutSignalInferred(t *testing.T) {
	diagnosis := &ChatDiagnosis{RootCause: ChatRootCause{Code: "idle_in_transaction"}}
	evidence := &PostgresEvidenceResult{
		Status:     EvidenceStatusOK,
		EvidenceID: "ev-act",
		Sessions:   []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 100}},
		DBLogEvidence: &PostgresDBLogEvidenceResult{
			Status:     EvidenceStatusOK,
			EvidenceID: "ev-dblog",
			ErrorLogs: []PostgresErrorLogEntry{
				{ErrorClass: "idle_session_timeout"},
				{ErrorClass: "other"},
				{ErrorClass: "idle_session_timeout"},
			},
		},
	}
	inferences := buildPostgresPlatformInferences(diagnosis, evidence)
	if len(inferences) != 2 {
		t.Fatalf("expected idle inference + timeout signal, got %+v", inferences)
	}
	sig := inferences[1]
	if sig.Confidence != InferenceConfidenceHigh || len(sig.Evidence) != 1 {
		t.Fatalf("signal inference malformed: %+v", sig)
	}
	if sig.Evidence[0].EvidenceID != "ev-dblog" || sig.Evidence[0].Pointer != "/error_logs/0" {
		t.Fatalf("signal must anchor first hit: %+v", sig.Evidence[0])
	}
}

func TestIdleSessionTimeoutSignalAbsent(t *testing.T) {
	diagnosis := &ChatDiagnosis{RootCause: ChatRootCause{Code: "idle_in_transaction"}}
	evidence := &PostgresEvidenceResult{
		Status:     EvidenceStatusOK,
		EvidenceID: "ev-act",
		Sessions:   []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 100}},
	}
	inferences := buildPostgresPlatformInferences(diagnosis, evidence)
	if len(inferences) != 1 {
		t.Fatalf("no db log evidence -> only base inference: %+v", inferences)
	}
}

func TestRecommendationTemplateTrustQualifiedAppName(t *testing.T) {
	diagnosis := &ChatDiagnosis{
		RootCause: ChatRootCause{Code: "idle_in_transaction"},
	}
	diagnosis.idleTransactions = &postgresSessionStatusFacts{
		Count:  1,
		Sample: PostgresSession{SessionID: 7, AppName: "payment-worker", DatabaseName: "orders", QueryID: "q-1"},
	}
	recs := postgresDiagnosisRecommendations(diagnosis)
	if len(recs) == 0 {
		t.Fatal("expected recommendations")
	}
	joined := ""
	for _, r := range recs {
		joined += r + "\n"
	}
	// application_name 是客户端自报值，模板不得表述为已验证的"应用 xxx"身份。
	if !strings.Contains(joined, "application_name 自报为「payment-worker」的连接方") {
		t.Fatalf("recommendations must trust-qualify self-reported app name: %q", joined)
	}
	for _, bad := range []string{"应用 payment-worker", "在应用 payment-worker"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("recommendations must not assert unverified identity %q: %q", bad, joined)
		}
	}
}

func TestPostgresSessionFactTrustQualifiedAppName(t *testing.T) {
	fact := postgresSessionFact(PostgresSession{SessionID: 7, SessionStatus: "idle in transaction", AppName: "payment-worker"})
	if !strings.Contains(fact, "application_name 自报为 payment-worker") {
		t.Fatalf("session fact must trust-qualify app name: %q", fact)
	}
	if strings.Contains(fact, "应用 payment-worker") {
		t.Fatalf("session fact must not assert verified identity: %q", fact)
	}
}

func TestPostgresIdleSampleDetailsTrustQualified(t *testing.T) {
	stats := &postgresSessionStatusFacts{
		Count:  1,
		Sample: PostgresSession{SessionID: 7, AppName: "payment-worker", DatabaseName: "orders"},
	}
	details := postgresIdleSampleDetails(stats)
	joined := ""
	for _, d := range details {
		joined += d + "\n"
	}
	if !strings.Contains(joined, "application_name 自报为 payment-worker") {
		t.Fatalf("idle details must trust-qualify app name: %q", joined)
	}
	if strings.Contains(joined, "应用 payment-worker") {
		t.Fatalf("idle details must not assert verified identity: %q", joined)
	}
}
