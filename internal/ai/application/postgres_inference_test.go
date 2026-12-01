package application

import "testing"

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
