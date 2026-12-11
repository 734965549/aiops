package pglongtx

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func classifyWith(payload *evidence.PostgresEvidenceResult) *engine.RootCause {
	return New().Classify(nil, []engine.Evidence{{
		EvidenceID: "ev-pg-1", Type: "postgres_activity", Status: "ok", Payload: payload,
	}})
}

func TestClassifyIdleInTransactionConfirmed(t *testing.T) {
	rc := classifyWith(&evidence.PostgresEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-pg-1",
		Sessions: []evidence.PostgresSession{
			{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 4500},
			{SessionID: 2, SessionStatus: "idle in transaction", TransactionExecutionTime: 1200},
		},
	})
	if rc == nil || rc.Code != "idle_in_transaction" || rc.Confidence != "high" {
		t.Fatalf("idle tx must classify confirmed: %+v", rc)
	}
	if !strings.Contains(rc.Summary, "2/2") || !strings.Contains(rc.Summary, "4500") {
		t.Fatalf("summary must carry stats: %s", rc.Summary)
	}
}

func TestClassifyLockWaitRequiresProvenEdge(t *testing.T) {
	// 只有 wait_event 信号无留证边 -> 不升级 lock_wait（design §5.5 语义保真）。
	rc := classifyWith(&evidence.PostgresEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-pg-1",
		Sessions: []evidence.PostgresSession{
			{SessionID: 1, SessionStatus: "active", TransactionExecutionTime: 300, WaitEventType: "Lock"},
		},
	})
	if rc != nil && rc.Code == "lock_wait" {
		t.Fatalf("unproven lock signal must not classify lock_wait: %+v", rc)
	}
	// 有留证边 -> suspected lock_wait。
	withEdge := &evidence.PostgresEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-pg-1",
		Sessions: []evidence.PostgresSession{{SessionID: 1, SessionStatus: "active", TransactionExecutionTime: 300}},
		LockEvidence: &evidence.PostgresLockEvidenceResult{
			Status: evidence.EvidenceStatusOK, EvidenceID: "ev-lock-1",
			Edges: []evidence.PostgresLockEdge{{
				Blocked:  evidence.PostgresLockParty{PID: 1, Captured: true},
				Blocking: evidence.PostgresLockParty{PID: 9, Captured: false},
			}},
		},
	}
	rc2 := classifyWith(withEdge)
	if rc2 == nil || rc2.Code != "lock_wait" {
		t.Fatalf("proven edge must classify lock_wait: %+v", rc2)
	}
	if !strings.Contains(rc2.Summary, "会话 1 被会话 9 阻塞") {
		t.Fatalf("summary must carry party pids: %s", rc2.Summary)
	}
	if len(rc2.EvidenceIDs) != 1 || rc2.EvidenceIDs[0] != "ev-lock-1" {
		t.Fatalf("lock classification must cite lock evidence: %+v", rc2.EvidenceIDs)
	}
}

func TestClassifyActiveLongQuery(t *testing.T) {
	rc := classifyWith(&evidence.PostgresEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-pg-1",
		Sessions: []evidence.PostgresSession{
			{SessionID: 5, SessionStatus: "active", TransactionExecutionTime: 900},
		},
	})
	if rc == nil || rc.Code != "active_long_query" {
		t.Fatalf("active long query must classify: %+v", rc)
	}
}

func TestClassifyEmptyBlockedProcessArraysDoNotExcludeActiveLongQuery(t *testing.T) {
	for _, raw := range []string{"[]", "{}", "0", "-1", "[0,-1]"} {
		rc := classifyWith(&evidence.PostgresEvidenceResult{
			Status: evidence.EvidenceStatusOK, EvidenceID: "ev-pg-1",
			Sessions: []evidence.PostgresSession{{
				SessionID: 5, SessionStatus: "active", TransactionExecutionTime: 900, BlockedProcessID: raw,
			}},
		})
		if rc == nil || rc.Code != "active_long_query" {
			t.Fatalf("%q must not exclude active_long_query: %+v", raw, rc)
		}
	}
}

func TestClassifyNilWhenNothingClassifiable(t *testing.T) {
	if rc := classifyWith(&evidence.PostgresEvidenceResult{Status: evidence.EvidenceStatusOK, EvidenceID: "ev-pg-1"}); rc != nil {
		t.Fatalf("empty evidence must not classify: %+v", rc)
	}
	if rc := classifyWith(nil); rc != nil {
		t.Fatalf("missing payload must not classify: %+v", rc)
	}
}
