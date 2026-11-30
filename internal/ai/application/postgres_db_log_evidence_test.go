package application

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestFinalizePostgresDBLogEvidencePersistsSnapshot(t *testing.T) {
	store := &fakePostgresEvidenceStore{}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status:    EvidenceStatusOK,
		Sessions:  []PostgresSession{{SessionID: 1}},
		DBLogEvidence: &PostgresDBLogEvidenceResult{
			Status: EvidenceStatusOK,
			SlowLogs: []PostgresSlowLogEntry{{
				Type: "SELECT", Count: "5", SQLHash: "h", SQLSummary: "SELECT t WHERE id = ?",
			}},
			ErrorLogs: []PostgresErrorLogEntry{{
				Level: "ERROR", ErrorClass: "deadlock_detected", ContentSummary: "deadlock detected",
			}},
		},
	}, 0)
	if store.dbLogCalls != 1 || store.savedDBLog == nil {
		t.Fatalf("db log snapshot must be persisted once: %+v", store)
	}
	dbLog := out.DBLogEvidence
	if dbLog == nil || dbLog.Status != EvidenceStatusOK || dbLog.EvidenceID == "" {
		t.Fatalf("db log evidence must be finalized ok: %+v", dbLog)
	}
	if dbLog.SchemaVersion != PostgresDBLogEvidenceSchemaV1 {
		t.Fatalf("schema version missing: %+v", dbLog)
	}
	if dbLog.OriginalCount != 2 || dbLog.RetainedCount != 2 {
		t.Fatalf("counts must cover slow+error entries: %+v", dbLog)
	}
}

func TestFinalizePostgresDBLogEvidenceFailsClosedOnPersistError(t *testing.T) {
	store := &fakePostgresEvidenceStore{dbLogErr: errors.New("db down")}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: []PostgresSession{{SessionID: 1}},
		DBLogEvidence: &PostgresDBLogEvidenceResult{
			Status:   EvidenceStatusOK,
			SlowLogs: []PostgresSlowLogEntry{{Type: "SELECT", SQLSummary: "SELECT t"}},
		},
	}, 0)
	if out.Status != EvidenceStatusOK {
		t.Fatalf("activity evidence must survive db log persist failure: %+v", out)
	}
	dbLog := out.DBLogEvidence
	if dbLog == nil || dbLog.Status != EvidenceStatusError || dbLog.Reason != "postgres_db_log_snapshot_persist_failed" {
		t.Fatalf("unpersisted db log must fail closed: %+v", dbLog)
	}
	if dbLog.EvidenceID != "" || len(dbLog.SlowLogs) != 0 {
		t.Fatalf("unpersisted entries must not support diagnosis: %+v", dbLog)
	}
}

func TestPostgresEvidenceAnchorsIncludeDBLog(t *testing.T) {
	anchors := postgresEvidenceAnchors(&PostgresEvidenceResult{
		EvidenceID: "ev-act", Status: EvidenceStatusOK, ResourceID: "res-1",
		LockEvidence:  &PostgresLockEvidenceResult{EvidenceID: "ev-lock", Status: EvidenceStatusOK},
		DBLogEvidence: &PostgresDBLogEvidenceResult{EvidenceID: "ev-dblog", Status: EvidenceStatusOK},
	})
	ids := make([]string, 0, len(anchors))
	for _, anchor := range anchors {
		ids = append(ids, anchor.ID)
		if anchor.ID == "ev-dblog" && anchor.ResourceID != "res-1" {
			t.Fatalf("db log anchor must inherit resource id: %+v", anchor)
		}
	}
	if strings.Join(ids, ",") != "ev-act,ev-lock,ev-dblog" {
		t.Fatalf("anchors must include db log: %v", ids)
	}
}

func TestPostgresDBLogFactsCiteEvidence(t *testing.T) {
	facts := postgresDBLogFacts(&PostgresDBLogEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-dblog",
		SlowLogs: []PostgresSlowLogEntry{{
			Type: "UPDATE", Count: "3", Time: "120.5", LockTime: "30.1",
			SQLSummary: "UPDATE orders SET status = ?", DatabaseName: "orders", StartTime: "2023-11-14 22:00:00",
		}},
		ErrorLogs: []PostgresErrorLogEntry{{
			Level: "ERROR", ErrorClass: "deadlock_detected", ContentSummary: "deadlock detected", Time: "2023-11-14 22:01:00",
		}},
	})
	if len(facts) != 2 {
		t.Fatalf("expected slow + error facts: %+v", facts)
	}
	for _, fact := range facts {
		if fact.EvidenceID != "ev-dblog" {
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

func TestPostgresDBLogFactsRequirePersistedEvidence(t *testing.T) {
	if facts := postgresDBLogFacts(&PostgresDBLogEvidenceResult{
		Status: EvidenceStatusError, SlowLogs: []PostgresSlowLogEntry{{Type: "SELECT"}},
	}); facts != nil {
		t.Fatalf("unpersisted evidence must not produce facts: %+v", facts)
	}
	if facts := postgresDBLogFacts(nil); facts != nil {
		t.Fatalf("nil evidence must not produce facts")
	}
}

func TestEvaluatePostgresLongTransactionProfileDBLogCoverage(t *testing.T) {
	withDBLog := &chatContextData{
		Alert:    longTransactionTestAlert(),
		Evidence: &MetricEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-metric", Metrics: []MetricEvidence{{Namespace: "SYS.RDS", Metric: "postgres_long_transaction", BreachPoints: 1}}},
		Postgres: &PostgresEvidenceResult{
			Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1",
			DBLogEvidence: &PostgresDBLogEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-dblog"},
		},
	}
	coverage := evaluatePostgresLongTransactionProfile(withDBLog)
	var dbLogItem *EvidenceCoverageItem
	for i := range coverage.Items {
		if coverage.Items[i].Evidence == "postgres_db_logs" {
			dbLogItem = &coverage.Items[i]
		}
	}
	if dbLogItem == nil {
		t.Fatalf("db log coverage item missing: %+v", coverage.Items)
	}
	if dbLogItem.Status != EvidenceCoverageOK || dbLogItem.EvidenceID != "ev-dblog" {
		t.Fatalf("collected db log must be covered ok: %+v", dbLogItem)
	}
	if dbLogItem.Level != "optional" {
		t.Fatalf("db log must stay optional and never block classification: %+v", dbLogItem)
	}

	without := evaluatePostgresLongTransactionProfile(&chatContextData{
		Alert:    longTransactionTestAlert(),
		Evidence: withDBLog.Evidence,
		Postgres: &PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1"},
	})
	for _, item := range without.Items {
		if item.Evidence == "postgres_db_logs" {
			if item.Status != EvidenceCoverageOptional {
				t.Fatalf("missing db log must degrade to optional_missing, never fail: %+v", item)
			}
		}
	}
	if without.Status == "required_missing" {
		t.Fatalf("optional db log absence must not block coverage: %+v", without)
	}
}

func TestBuildPostgresDiagnosisIncludesDBLogFacts(t *testing.T) {
	diagnosis := buildPostgresDiagnosis(&chatContextData{
		Alert: longTransactionTestAlert(),
		Postgres: &PostgresEvidenceResult{
			Status: EvidenceStatusOK, EvidenceID: "ev-pg",
			Sessions: []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 60}},
			DBLogEvidence: &PostgresDBLogEvidenceResult{
				Status: EvidenceStatusOK, EvidenceID: "ev-dblog",
				ErrorLogs: []PostgresErrorLogEntry{{Level: "ERROR", ErrorClass: "deadlock_detected", ContentSummary: "deadlock detected"}},
			},
		},
	})
	joined := ""
	for _, fact := range diagnosis.Facts {
		joined += fact.Statement + "\n"
	}
	if !strings.Contains(joined, "deadlock_detected") {
		t.Fatalf("db log facts must enter diagnosis: %s", joined)
	}
}

func TestCapPostgresDBLogEvidenceBytesKeepsBothSides(t *testing.T) {
	evidence := &PostgresDBLogEvidenceResult{
		Status: EvidenceStatusOK,
		SlowLogs: []PostgresSlowLogEntry{
			{Type: "SELECT", SQLSummary: strings.Repeat("s", 400)},
			{Type: "UPDATE", SQLSummary: strings.Repeat("s", 400)},
		},
		ErrorLogs: []PostgresErrorLogEntry{
			{Level: "ERROR", ContentSummary: strings.Repeat("e", 400)},
			{Level: "ERROR", ContentSummary: strings.Repeat("e", 400)},
			{Level: "ERROR", ContentSummary: strings.Repeat("e", 400)},
			{Level: "ERROR", ContentSummary: strings.Repeat("e", 400)},
		},
	}
	capped, err := capPostgresDBLogEvidenceBytes(evidence, 1200)
	if err != nil {
		t.Fatalf("cap: %v", err)
	}
	if !capped.Truncated {
		t.Fatalf("over-budget evidence must be marked truncated")
	}
	if len(capped.SlowLogs) == 0 {
		t.Fatalf("slow logs must not be zeroed wholesale: %+v", capped)
	}
	if len(capped.ErrorLogs) == 0 {
		t.Fatalf("error logs must not be zeroed wholesale: %+v", capped)
	}
	if capped.RetainedCount != len(capped.SlowLogs)+len(capped.ErrorLogs) {
		t.Fatalf("retained count must match entries: %+v", capped)
	}
}

func TestEvidencePayloadIndexIncludesDBLog(t *testing.T) {
	data := &chatContextData{
		Postgres: &PostgresEvidenceResult{
			Status: EvidenceStatusOK, EvidenceID: "ev-pg",
			DBLogEvidence: &PostgresDBLogEvidenceResult{
				Status: EvidenceStatusOK, EvidenceID: "ev-dblog",
				ErrorLogs: []PostgresErrorLogEntry{{Level: "ERROR", ErrorClass: "deadlock_detected"}},
			},
		},
	}
	index := buildEvidencePayloadIndex(data)
	if !evidenceAnchorValid(ChatEvidenceAnchor{EvidenceID: "ev-dblog", Pointer: "/error_logs/0"}, map[string]struct{}{"ev-dblog": {}}, index) {
		t.Fatalf("db log pointer must resolve in payload index")
	}
}
