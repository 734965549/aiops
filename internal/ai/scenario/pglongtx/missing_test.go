package pglongtx

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/evidence"
)

func TestMissingEvidenceNilActivity(t *testing.T) {
	got := MissingEvidence(nil)
	want := "postgres_activity,postgres_lock,postgres_wait_events,postgres_top_sql"
	if strings.Join(got, ",") != want {
		t.Fatalf("nil activity missing evidence: %v", got)
	}
}

func TestMissingEvidenceErrorStatus(t *testing.T) {
	got := MissingEvidence(&evidence.PostgresEvidenceResult{Status: evidence.EvidenceStatusError})
	if strings.Join(got, ",") != "postgres_activity,postgres_lock" {
		t.Fatalf("error status order: %v", got)
	}
}

func TestMissingEvidenceLockSignalBeforeAppLogs(t *testing.T) {
	// 锁信号无留证边 + 空闲事务缺应用日志：postgres_lock 必须先于 application_logs。
	got := MissingEvidence(&evidence.PostgresEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-1",
		Sessions: []evidence.PostgresSession{
			{SessionID: 1, SessionStatus: "active", TransactionExecutionTime: 100, WaitEventType: "Lock"},
			{SessionID: 2, SessionStatus: "idle in transaction", TransactionExecutionTime: 400},
		},
	})
	if strings.Join(got, ",") != "postgres_lock,application_logs" {
		t.Fatalf("order must be postgres_lock then application_logs: %v", got)
	}
}

func TestMissingEvidenceEmptyBlockedProcessArraysDoNotRequireLockSnapshot(t *testing.T) {
	for _, raw := range []string{"[]", "{}", "0", "-1", "[0,-1]"} {
		got := MissingEvidence(&evidence.PostgresEvidenceResult{
			Status: evidence.EvidenceStatusOK, EvidenceID: "ev-1",
			Sessions: []evidence.PostgresSession{{
				SessionID: 1, SessionStatus: "active", TransactionExecutionTime: 400, BlockedProcessID: raw,
			}},
		})
		for _, item := range got {
			if item == "postgres_lock" {
				t.Fatalf("%q must not require postgres_lock evidence: %v", raw, got)
			}
		}
	}
}

func TestMissingEvidenceMalformedBlockedProcessStillRequiresLockEvidence(t *testing.T) {
	got := MissingEvidence(&evidence.PostgresEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-1",
		Sessions: []evidence.PostgresSession{{
			SessionID: 1, SessionStatus: "active", TransactionExecutionTime: 400, BlockedProcessID: "not-an-array",
		}},
	})
	found := false
	for _, item := range got {
		if item == "postgres_lock" {
			found = true
		}
	}
	if !found {
		t.Fatalf("malformed blocked_process_id must remain a lock evidence gap: %v", got)
	}
}

func TestMissingEvidenceProvenEdgesNoAppLogs(t *testing.T) {
	// 分类在 lock_wait 提前返回，不到达 idle 分支——不追加 application_logs。
	got := MissingEvidence(&evidence.PostgresEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-1",
		Sessions: []evidence.PostgresSession{
			{SessionID: 2, SessionStatus: "idle in transaction", TransactionExecutionTime: 400},
		},
		LockEvidence: &evidence.PostgresLockEvidenceResult{
			Status: evidence.EvidenceStatusOK, EvidenceID: "ev-lock",
			Edges: []evidence.PostgresLockEdge{{
				Blocked:  evidence.PostgresLockParty{PID: 2, Captured: true},
				Blocking: evidence.PostgresLockParty{PID: 9},
			}},
		},
	})
	if len(got) != 0 {
		t.Fatalf("proven edges must not append anything: %v", got)
	}
}

func TestMissingEvidenceCollectorBasePreserved(t *testing.T) {
	got := MissingEvidence(&evidence.PostgresEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-1",
		MissingEvidence: []string{"postgres_top_sql"},
	})
	if len(got) != 1 || got[0] != "postgres_top_sql" {
		t.Fatalf("collector gaps must passthrough: %v", got)
	}
}

func TestMissingEvidenceDedup(t *testing.T) {
	got := MissingEvidence(&evidence.PostgresEvidenceResult{
		Status:          evidence.EvidenceStatusError,
		MissingEvidence: []string{"postgres_activity"},
	})
	if strings.Join(got, ",") != "postgres_activity,postgres_lock" {
		t.Fatalf("must dedup: %v", got)
	}
}
