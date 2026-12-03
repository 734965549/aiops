package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestParsePostgresBlockingPIDs(t *testing.T) {
	cases := []struct {
		raw   string
		want  []int32
		valid bool
	}{
		{raw: "", valid: true},
		{raw: "[]", valid: true},
		{raw: "{}", valid: true},
		{raw: "[102,103]", want: []int32{102, 103}, valid: true},
		{raw: "{102,103}", want: []int32{102, 103}, valid: true},
		{raw: "\"[102]\"", want: []int32{102}, valid: true},
		{raw: "102", want: []int32{102}, valid: true},
		{raw: "102,102", want: []int32{102}, valid: true},
		{raw: "0,-1", valid: true},
		{raw: "abc", valid: false},
		{raw: "[102", valid: false},
		{raw: "[abc]", valid: false},
	}
	for _, tc := range cases {
		got, valid := parsePostgresBlockingPIDs(tc.raw)
		if valid != tc.valid {
			t.Fatalf("%q valid=%v, want %v", tc.raw, valid, tc.valid)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("%q pids=%v, want %v", tc.raw, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%q pids=%v, want %v", tc.raw, got, tc.want)
			}
		}
	}
}

func TestPostgresHasBlockedProcessTreatsSentinelListsAsNoBlocker(t *testing.T) {
	for _, raw := range []string{"0", "-1", "0,-1", "[0,-1]", "{0,-1}", "[]", ""} {
		if postgresHasBlockedProcess(raw) {
			t.Fatalf("%q must not be treated as a blocking process", raw)
		}
	}
	for _, raw := range []string{"102", "[102]", "not-an-array"} {
		if !postgresHasBlockedProcess(raw) {
			t.Fatalf("%q must remain a lock signal", raw)
		}
	}
}

func TestDerivePostgresLockEvidenceBuildsDesensitizedEdges(t *testing.T) {
	activity := &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-activity", Provider: "huawei_cloud",
		ProjectID: "p-1", ResourceID: "res-1", InstanceID: "instance-1",
		WindowStart: 1700000000, WindowEnd: 1700003600, CollectedAt: 1700003700,
		Sessions: []PostgresSession{
			{
				SessionID: 101, SessionStatus: "active", WaitEventType: "Lock", WaitEventName: "tuple",
				BlockedProcessID: "[102,103]", SampleTime: "2026-05-05 10:00:00", DatabaseName: "orders",
				QueryID: "q-blocked", UserHash: "u:secret", SQLSummary: "UPDATE orders SET status = 'private'",
			},
			{SessionID: 102, SessionStatus: "active", QueryID: "q-blocking", SampleTime: "2026-05-05 09:59:59"},
		},
	}
	lock := derivePostgresLockEvidence(activity)
	if lock == nil || lock.Status != EvidenceStatusOK || lock.SchemaVersion != PostgresLockEvidenceSchemaV1 {
		t.Fatalf("unexpected lock evidence: %+v", lock)
	}
	if lock.SourceEvidenceID != "ev-activity" || lock.CollectionSource != postgresLockCollectionSource {
		t.Fatalf("lock source metadata missing: %+v", lock)
	}
	if len(lock.Edges) != 2 {
		t.Fatalf("expected 2 lock edges, got %+v", lock.Edges)
	}
	first, second := lock.Edges[0], lock.Edges[1]
	if first.Blocked.PID != 101 || first.Blocking.PID != 102 || !first.Blocking.Captured {
		t.Fatalf("captured blocking edge wrong: %+v", first)
	}
	if first.Blocking.QueryID != "q-blocking" || first.Blocked.QueryID != "q-blocked" {
		t.Fatalf("query ids must be carried in desensitized parties: %+v", first)
	}
	if second.Blocking.PID != 103 || second.Blocking.Captured {
		t.Fatalf("uncaptured blocking edge wrong: %+v", second)
	}
	if len(lock.Limitations) == 0 || lock.Limitations[0] != postgresLockModeObjectLimitation {
		t.Fatalf("lock mode/object limitation missing: %+v", lock.Limitations)
	}
	raw, err := json.Marshal(lock)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"private", "u:secret", "sql_summary", "user_hash", "client_addr"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("lock payload leaked %q: %s", forbidden, raw)
		}
	}
}

func TestDerivePostgresLockEvidenceRecordsInvalidAndMissingBlocker(t *testing.T) {
	lock := derivePostgresLockEvidence(&PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-activity",
		Sessions: []PostgresSession{
			{SessionID: 101, WaitEventType: "Lock", BlockedProcessID: "not-an-array"},
			{SessionID: 102, WaitEventType: "Lock"},
		},
	})
	if lock == nil {
		t.Fatal("lock evidence must exist when lock wait is present")
	}
	if len(lock.Edges) != 0 {
		t.Fatalf("invalid blocker must not produce edges: %+v", lock.Edges)
	}
	if len(lock.CollectionErrors) != 1 || lock.CollectionErrors[0] != "lock_edges:invalid_blocked_process_id" {
		t.Fatalf("invalid blocked_process_id not recorded: %+v", lock.CollectionErrors)
	}
	if len(lock.MissingEvidence) != 1 || lock.MissingEvidence[0] != "postgres_lock" {
		t.Fatalf("missing blocking relationship not recorded: %+v", lock.MissingEvidence)
	}
}

func TestFinalizePostgresEvidencePersistsIndependentLockSnapshot(t *testing.T) {
	store := &fakePostgresEvidenceStore{}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status: EvidenceStatusOK,
		Sessions: []PostgresSession{
			{SessionID: 101, WaitEventType: "Lock", BlockedProcessID: "[102]", SampleTime: "2026-05-05 10:00:00"},
			{SessionID: 102, SessionStatus: "active", QueryID: "q-blocking"},
		},
	}, 0)
	if out.Status != EvidenceStatusOK || out.LockEvidence == nil {
		t.Fatalf("lock evidence missing: %+v", out)
	}
	if out.LockEvidence.EvidenceID == "" || out.LockEvidence.EvidenceID == out.EvidenceID {
		t.Fatalf("lock evidence id must be independent: activity=%q lock=%+v", out.EvidenceID, out.LockEvidence)
	}
	if store.lockCalls != 1 || store.savedLock == nil {
		t.Fatalf("lock snapshot was not persisted: calls=%d saved=%+v", store.lockCalls, store.savedLock)
	}
	if store.savedLock.SourceEvidenceID != out.EvidenceID || len(store.savedLock.Edges) != 1 {
		t.Fatalf("persisted lock snapshot wrong: %+v", store.savedLock)
	}
	for _, missing := range out.MissingEvidence {
		if missing == "postgres_lock" {
			t.Fatalf("valid lock edge must not be marked missing: %+v", out.MissingEvidence)
		}
	}
}

func TestFinalizePostgresEvidenceSkipsLockSnapshotWithoutLockSignal(t *testing.T) {
	store := &fakePostgresEvidenceStore{}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: []PostgresSession{{SessionID: 1, SessionStatus: "active", TransactionExecutionTime: 60}},
	}, 0)
	if out.Status != EvidenceStatusOK || out.LockEvidence != nil || store.lockCalls != 0 {
		t.Fatalf("lock snapshot must not be emitted without lock signal: out=%+v calls=%d", out, store.lockCalls)
	}
}

func TestFinalizePostgresEvidenceFailsClosedOnLockPersistError(t *testing.T) {
	store := &fakePostgresEvidenceStore{lockErr: errors.New("db down")}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status: EvidenceStatusOK,
		Sessions: []PostgresSession{
			{SessionID: 101, WaitEventType: "Lock", BlockedProcessID: "[102]"},
		},
	}, 0)
	if out.Status != EvidenceStatusError || out.Reason != "postgres_lock_snapshot_persist_failed" || out.EvidenceID != "" || out.LockEvidence != nil {
		t.Fatalf("unpersisted lock evidence must fail closed: %+v", out)
	}
	found := false
	for _, missing := range out.MissingEvidence {
		if missing == "postgres_lock" {
			found = true
		}
	}
	if !found {
		t.Fatalf("postgres_lock missing evidence not recorded: %+v", out.MissingEvidence)
	}
}

func TestPostgresDiagnosisUsesIndependentLockEvidence(t *testing.T) {
	activityID := "ev-123e4567-e89b-42d3-a456-426614174000"
	lockID := "ev-123e4567-e89b-42d3-a456-426614174001"
	diagnosis := buildPostgresDiagnosis(&chatContextData{Alert: longTransactionTestAlert(), Postgres: &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: activityID,
		Sessions: []PostgresSession{{SessionID: 101, WaitEventType: "Lock", BlockedProcessID: "[102]"}},
		LockEvidence: &PostgresLockEvidenceResult{
			Status: EvidenceStatusOK, EvidenceID: lockID,
			Edges: []PostgresLockEdge{{
				SampleTime: "2026-05-05 10:00:00",
				Blocked:    PostgresLockParty{PID: 101, Captured: true},
				Blocking:   PostgresLockParty{PID: 102, Captured: true, SessionStatus: "active", QueryID: "q-blocking"},
			}},
		},
	}})
	if diagnosis.RootCause.Code != "lock_wait" || diagnosis.RootCause.Status != "suspected" {
		t.Fatalf("unexpected lock root cause: %+v", diagnosis.RootCause)
	}
	if len(diagnosis.RootCause.EvidenceIDs) != 2 || diagnosis.RootCause.EvidenceIDs[0] != activityID || diagnosis.RootCause.EvidenceIDs[1] != lockID {
		t.Fatalf("root cause must cite activity and lock evidence: %+v", diagnosis.RootCause.EvidenceIDs)
	}
	var lockFact *ChatDiagnosisFact
	for i := range diagnosis.Facts {
		if diagnosis.Facts[i].EvidenceID == lockID {
			lockFact = &diagnosis.Facts[i]
		}
	}
	if lockFact == nil || lockFact.Pointer != "/edges/0" {
		t.Fatalf("lock fact with independent evidence pointer missing: %+v", diagnosis.Facts)
	}
	if !strings.Contains(lockFact.Statement, "会话 101 被会话 102 阻塞") || !strings.Contains(lockFact.Statement, "锁模式和对象细节未由 RDS 历史会话 API 返回") {
		t.Fatalf("lock fact is not explicit/conservative: %q", lockFact.Statement)
	}
	if strings.Contains(diagnosis.RootCause.Statement, "终止会话") || strings.Contains(diagnosis.RootCause.Statement, "kill") {
		t.Fatalf("root cause must not recommend killing sessions: %q", diagnosis.RootCause.Statement)
	}
}

func TestPostgresDiagnosisMarksUnpersistedLockRelationshipMissing(t *testing.T) {
	diagnosis := buildPostgresDiagnosis(&chatContextData{Alert: longTransactionTestAlert(), Postgres: &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-pg-lock",
		Sessions: []PostgresSession{{SessionID: 101, WaitEventType: "Lock", BlockedProcessID: "[102]"}},
	}})
	if diagnosis.RootCause.Code != "undetermined" || diagnosis.RootCause.Status != "undetermined" || !strings.Contains(diagnosis.RootCause.Statement, "缺少已留证") {
		t.Fatalf("missing lock snapshot must stay undetermined: %+v", diagnosis.RootCause)
	}
	found := false
	for _, missing := range diagnosis.MissingEvidence {
		if missing == "postgres_lock" {
			found = true
		}
	}
	if !found {
		t.Fatalf("postgres_lock missing evidence missing: %+v", diagnosis.MissingEvidence)
	}
}

func TestUnprovenLockSignalDoesNotSuppressDirectIdleEvidence(t *testing.T) {
	diagnosis := buildPostgresDiagnosis(&chatContextData{Alert: longTransactionTestAlert(), Postgres: &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-pg-mixed",
		Sessions: []PostgresSession{
			{SessionID: 101, WaitEventType: "Lock"},
			{SessionID: 102, SessionStatus: "idle in transaction", TransactionExecutionTime: 600},
		},
	}})
	if diagnosis.RootCause.Code != "idle_in_transaction" || diagnosis.RootCause.Status != "confirmed" {
		t.Fatalf("unproven lock signal must not suppress direct idle evidence: %+v", diagnosis.RootCause)
	}
	missing := strings.Join(diagnosis.MissingEvidence, ",")
	if !strings.Contains(missing, "postgres_lock") || !strings.Contains(missing, "application_logs") {
		t.Fatalf("lock gap and application log gap must both remain visible: %+v", diagnosis.MissingEvidence)
	}
}

func TestPersistedLockEdgesClassifyEvenWhenActivitySessionsAreTruncated(t *testing.T) {
	lockID := "ev-123e4567-e89b-42d3-a456-426614174001"
	diagnosis := buildPostgresDiagnosis(&chatContextData{Alert: longTransactionTestAlert(), Postgres: &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-pg-truncated",
		LockEvidence: &PostgresLockEvidenceResult{
			Status: EvidenceStatusOK, EvidenceID: lockID,
			Edges: []PostgresLockEdge{{Blocked: PostgresLockParty{PID: 101, Captured: true}, Blocking: PostgresLockParty{PID: 102}}},
		},
	}})
	if diagnosis.RootCause.Code != "lock_wait" || diagnosis.RootCause.Status != "suspected" {
		t.Fatalf("persisted lock edge must classify even when activity rows were capped: %+v", diagnosis.RootCause)
	}
}

func TestLockEvidenceParticipatesInValidationAuditAndLinks(t *testing.T) {
	activityID := "ev-123e4567-e89b-42d3-a456-426614174000"
	lockID := "ev-123e4567-e89b-42d3-a456-426614174001"
	data := withEvidenceEnvelopes(&chatContextData{Postgres: &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: activityID, ResourceID: "res-1",
		LockEvidence: &PostgresLockEvidenceResult{Status: EvidenceStatusOK, EvidenceID: lockID, ResourceID: "res-1"},
	}})
	answer := &ChatAnswer{Summary: "锁阻塞关系见 " + lockID, Evidence: []string{"observability evidence " + lockID}}
	if validation := validateAnswerReferences(answer, data); validation.failed() {
		t.Fatalf("ok lock evidence citation must be supported: %+v", validation)
	}
	if len(answer.Evidence) != 1 || !strings.Contains(answer.Evidence[0], lockID) {
		t.Fatalf("lock evidence citation was incorrectly scrubbed: %+v", answer.Evidence)
	}
	var audited bool
	for _, entry := range evidenceAuditEntries(data) {
		if entry["evidence_id"] == lockID && entry["status"] == EvidenceStatusOK {
			audited = true
		}
	}
	if !audited {
		t.Fatalf("lock evidence missing from audit anchors: %+v", evidenceAuditEntries(data))
	}
	links := &fakeEvidenceLinkPort{}
	linkEvidenceBestEffort(context.Background(), links, data, evidenceSubject{Type: EvidenceSubjectAlert, ID: "al-1"})
	var linked bool
	for _, call := range links.calls {
		if call[0] == lockID && call[1] == EvidenceSubjectAlert && call[3] == EvidenceRelationSupporting {
			linked = true
		}
	}
	if !linked {
		t.Fatalf("lock evidence was not linked as supporting: %+v", links.calls)
	}
}

func TestFinalizePostgresEvidenceMarksLockSourceTruncationWithoutConfusingPayloadTruncation(t *testing.T) {
	sessions := []PostgresSession{
		{SessionID: 101, WaitEventType: "Lock", BlockedProcessID: "[102]", SampleTime: "2026-05-05 10:00:00"},
		{SessionID: 102, SessionStatus: "active", QueryID: "q-blocking"},
	}
	for i := 0; i < 80; i++ {
		sessions = append(sessions, PostgresSession{SessionID: int32(200 + i), AppName: "very-long-application-name", QueryID: "filler-query-id"})
	}
	store := &fakePostgresEvidenceStore{}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status: EvidenceStatusOK, Sessions: sessions,
	}, 1200)
	if out.Status != EvidenceStatusOK || !out.Truncated {
		t.Fatalf("activity must be truncated for this fixture: %+v", out)
	}
	if out.LockEvidence == nil || len(out.LockEvidence.Edges) != 1 {
		t.Fatalf("lock evidence must retain the blocked/blocking edge: %+v", out.LockEvidence)
	}
	if out.LockEvidence.Truncated || out.LockEvidence.Reason == "truncated" {
		t.Fatalf("source truncation must not be misreported as lock payload truncation: %+v", out.LockEvidence)
	}
	foundLimitation := false
	for _, limitation := range out.LockEvidence.Limitations {
		if limitation == postgresLockSourceTruncatedLimitation {
			foundLimitation = true
		}
	}
	if !foundLimitation {
		t.Fatalf("source_activity_truncated limitation missing: %+v", out.LockEvidence.Limitations)
	}
}

func TestCapPostgresLockEvidenceBytes(t *testing.T) {
	lock := &PostgresLockEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-lock", SchemaVersion: PostgresLockEvidenceSchemaV1,
		OriginalCount: 0, RetainedCount: 0,
	}
	for i := 0; i < 30; i++ {
		lock.Edges = append(lock.Edges, PostgresLockEdge{
			SampleTime: "2026-05-05 10:00:00", DatabaseName: "database-name",
			Blocked:  PostgresLockParty{PID: int32(100 + i), Captured: true, QueryID: "blocked-query-id"},
			Blocking: PostgresLockParty{PID: int32(200 + i), Captured: true, QueryID: "blocking-query-id"},
		})
	}
	lock.OriginalCount = len(lock.Edges)
	lock.RetainedCount = len(lock.Edges)
	capped, err := capPostgresLockEvidenceBytes(lock, 1200)
	if err != nil {
		t.Fatalf("cap lock evidence: %v", err)
	}
	if capped == lock {
		t.Fatal("oversized lock evidence must be cloned before mutation")
	}
	if !capped.Truncated || capped.Reason != "truncated" || capped.OriginalCount != 30 || capped.RetainedCount != len(capped.Edges) || capped.RetainedCount >= 30 {
		t.Fatalf("unexpected lock cap metadata: %+v", capped)
	}
	raw, err := json.Marshal(capped)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > 1200 {
		t.Fatalf("capped lock payload still exceeds limit: %d", len(raw))
	}
}

func TestDerivePostgresLockEvidenceMarksPartialChainAsLimitation(t *testing.T) {
	lock := derivePostgresLockEvidence(&PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-activity",
		Sessions: []PostgresSession{
			{SessionID: 101, WaitEventType: "Lock", BlockedProcessID: "[102]"},
			{SessionID: 102, SessionStatus: "active"},
			{SessionID: 103, WaitEventType: "Lock"},
		},
	})
	if len(lock.Edges) != 1 {
		t.Fatalf("expected one valid edge: %+v", lock.Edges)
	}
	for _, missing := range lock.MissingEvidence {
		if missing == "postgres_lock" {
			t.Fatalf("partial chain must not mark postgres_lock wholly missing: %+v", lock.MissingEvidence)
		}
	}
	found := false
	for _, limitation := range lock.Limitations {
		if limitation == postgresLockPartialChainLimitation {
			found = true
		}
	}
	if !found {
		t.Fatalf("partial_blocking_chain limitation missing: %+v", lock.Limitations)
	}
}
