package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
)

type fakePostgresEvidenceStore struct {
	mu              sync.Mutex
	saved           *PostgresEvidenceResult
	savedLock       *PostgresLockEvidenceResult
	savedTopSQL     *PostgresTopSQLEvidenceResult
	savedWaitEvents *PostgresWaitEventEvidenceResult
	savedDBLog      *PostgresDBLogEvidenceResult
	savedWorkload   *WorkloadResolutionEvidenceResult
	savedAppLog     *ApplicationLogEvidenceResult
	savedTrace      *TraceEvidenceResult
	savedRDSParams  *RDSParametersEvidenceResult
	savedAppMetrics *ApplicationMetricsEvidenceResult
	err             error
	lockErr         error
	topSQLErr       error
	waitEventErr    error
	dbLogErr        error
	workloadErr     error
	appLogErr       error
	traceErr        error
	calls           int
	lockCalls       int
	topSQLCalls     int
	waitEventCalls  int
	dbLogCalls      int
	workloadCalls   int
	appLogCalls     int
	traceCalls      int
	rdsParamsCalls  int
	appMetricsCalls int

	savedHeldLocks *PostgresHeldLocksEvidenceResult
	heldLocksCalls int
	heldLocksErr   error

	savedK8sEvents *K8sWorkloadEventsResult
	k8sEventsCalls int
	k8sEventsErr   error

	savedCMDBTopology  *CMDBTopologyResult
	cmdbTopologyCalls  int
	cmdbTopologyErr    error
}

func (f *fakePostgresEvidenceStore) SavePostgres(_ context.Context, _ PostgresEvidenceQuery, evidence *PostgresEvidenceResult) error {
	f.saved = clonePostgresEvidence(evidence)
	f.calls++
	return f.err
}

func (f *fakePostgresEvidenceStore) SavePostgresLock(_ context.Context, _ PostgresEvidenceQuery, evidence *PostgresLockEvidenceResult) error {
	f.savedLock = clonePostgresLockEvidence(evidence)
	f.lockCalls++
	return f.lockErr
}

func (f *fakePostgresEvidenceStore) SavePostgresTopSQL(_ context.Context, _ PostgresEvidenceQuery, evidence *PostgresTopSQLEvidenceResult) error {
	f.savedTopSQL = clonePostgresTopSQLEvidence(evidence)
	f.topSQLCalls++
	return f.topSQLErr
}

func (f *fakePostgresEvidenceStore) SavePostgresWaitEvents(_ context.Context, _ PostgresEvidenceQuery, evidence *PostgresWaitEventEvidenceResult) error {
	f.savedWaitEvents = clonePostgresWaitEventEvidence(evidence)
	f.waitEventCalls++
	return f.waitEventErr
}

func (f *fakePostgresEvidenceStore) SaveApplicationLog(_ context.Context, _ PostgresEvidenceQuery, evidence *ApplicationLogEvidenceResult) error {
	f.savedAppLog = cloneApplicationLogEvidence(evidence)
	f.appLogCalls++
	return f.appLogErr
}

func (f *fakePostgresEvidenceStore) SaveTraceEvidence(_ context.Context, _ PostgresEvidenceQuery, evidence *TraceEvidenceResult) error {
	f.savedTrace = cloneTraceEvidence(evidence)
	f.traceCalls++
	return f.traceErr
}

func (f *fakePostgresEvidenceStore) SaveRDSParameters(_ context.Context, _ PostgresEvidenceQuery, evidence *RDSParametersEvidenceResult) error {
	f.savedRDSParams = cloneRDSParametersEvidence(evidence)
	f.rdsParamsCalls++
	return nil
}

func (f *fakePostgresEvidenceStore) SaveApplicationMetrics(_ context.Context, _ PostgresEvidenceQuery, evidence *ApplicationMetricsEvidenceResult) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.savedAppMetrics = cloneApplicationMetricsEvidence(evidence)
	f.appMetricsCalls++
	return nil
}

func (f *fakePostgresEvidenceStore) SavePostgresDBLog(_ context.Context, _ PostgresEvidenceQuery, evidence *PostgresDBLogEvidenceResult) error {
	f.savedDBLog = clonePostgresDBLogEvidence(evidence)
	f.dbLogCalls++
	return f.dbLogErr
}

func (f *fakePostgresEvidenceStore) SavePostgresWorkloadResolution(_ context.Context, _ PostgresEvidenceQuery, evidence *WorkloadResolutionEvidenceResult) error {
	f.savedWorkload = cloneWorkloadResolutionEvidence(evidence)
	f.workloadCalls++
	return f.workloadErr
}

func (f *fakePostgresEvidenceStore) SavePostgresHeldLocks(_ context.Context, _ PostgresEvidenceQuery, evidence *PostgresHeldLocksEvidenceResult) error {
	f.savedHeldLocks = evidence
	f.heldLocksCalls++
	return f.heldLocksErr
}

func (f *fakePostgresEvidenceStore) SaveK8sWorkloadEvents(_ context.Context, _ PostgresEvidenceQuery, evidence *K8sWorkloadEventsResult) error {
	f.savedK8sEvents = cloneK8sWorkloadEventsEvidence(evidence)
	f.k8sEventsCalls++
	return f.k8sEventsErr
}

func (f *fakePostgresEvidenceStore) SaveCMDBTopology(_ context.Context, _ CMDBTopologyQuery, evidence *CMDBTopologyResult) error {
	if evidence != nil {
		cloned := *evidence
		f.savedCMDBTopology = &cloned
	}
	f.cmdbTopologyCalls++
	return f.cmdbTopologyErr
}

func TestFinalizePostgresEvidenceSortsAndPersistsFinalSnapshot(t *testing.T) {
	store := &fakePostgresEvidenceStore{}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status: EvidenceStatusOK,
		Sessions: []PostgresSession{
			{SessionID: 1, SessionStatus: "active", TransactionExecutionTime: 10},
			{SessionID: 2, SessionStatus: "active", WaitEventType: "Lock", TransactionExecutionTime: 5},
		},
	}, 0)
	if out.Status != EvidenceStatusOK || out.EvidenceID == "" || store.saved == nil {
		t.Fatalf("snapshot was not persisted: %+v", out)
	}
	if len(out.Sessions) != 0 || len(out.SessionLifecycles) != 2 || out.SessionLifecycles[0].SessionID != 2 {
		t.Fatalf("lock-wait lifecycle must be prioritized in v2 payload: %+v", out.SessionLifecycles)
	}
	if out.SessionLifecycles[0].FirstSample.SessionID != 2 || out.SessionLifecycles[0].LastSample.SessionID != 2 {
		t.Fatalf("first/last sample must be preserved: %+v", out.SessionLifecycles[0])
	}
	if out.OriginalCount != 2 || out.RetainedCount != 2 || out.SourceSessionSampleCount != 2 || out.SchemaVersion != PostgresEvidenceSchemaV2 {
		t.Fatalf("unexpected snapshot metadata: %+v", out)
	}
}

func TestFinalizePostgresEvidenceFailsClosedOnPersistError(t *testing.T) {
	store := &fakePostgresEvidenceStore{err: errors.New("db down")}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status: EvidenceStatusOK, Sessions: []PostgresSession{{SessionID: 1}},
	}, 0)
	if out.Status != EvidenceStatusError || out.Reason != "postgres_snapshot_persist_failed" || out.EvidenceID != "" || len(out.Sessions) != 0 {
		t.Fatalf("unpersisted evidence must not support diagnosis: %+v", out)
	}
}

func TestFinalizePostgresEvidenceTruncatesWithoutLosingCounts(t *testing.T) {
	sessions := make([]PostgresSession, 100)
	for i := range sessions {
		sessions[i] = PostgresSession{SessionID: int32(i), AppName: "long-application-name", QueryID: "query-id"}
	}
	store := &fakePostgresEvidenceStore{}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status: EvidenceStatusOK, Sessions: sessions,
	}, 1024)
	if out.Status != EvidenceStatusOK || !out.Truncated || out.Reason != "truncated" {
		t.Fatalf("unexpected truncation result: %+v", out)
	}
	if out.OriginalCount != 100 || out.RetainedCount >= out.OriginalCount || store.saved == nil {
		t.Fatalf("truncation counts missing: %+v", out)
	}
}

func TestBuildPostgresDiagnosisClassifiesEvidence(t *testing.T) {
	cases := []struct {
		name       string
		sessions   []PostgresSession
		wantCode   string
		wantStatus string
	}{
		{name: "lock without blocking evidence", sessions: []PostgresSession{{SessionID: 1, WaitEventType: "Lock"}}, wantCode: "undetermined", wantStatus: "undetermined"},
		{name: "idle", sessions: []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 60}}, wantCode: "idle_in_transaction", wantStatus: "confirmed"},
		{name: "active", sessions: []PostgresSession{{SessionID: 1, SessionStatus: "active", TransactionExecutionTime: 60}}, wantCode: "active_long_query", wantStatus: "suspected"},
		{name: "empty", sessions: nil, wantCode: "undetermined", wantStatus: "undetermined"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := &chatContextData{Alert: longTransactionTestAlert(), Postgres: &PostgresEvidenceResult{
				Status: EvidenceStatusOK, EvidenceID: "ev-pg-1", Sessions: tc.sessions,
			}}
			diagnosis := buildPostgresDiagnosis(data)
			if diagnosis.RootCause.Code != tc.wantCode {
				t.Fatalf("root cause = %q, want %q", diagnosis.RootCause.Code, tc.wantCode)
			}
			if diagnosis.RootCause.Status != tc.wantStatus {
				t.Fatalf("root status = %q, want %q", diagnosis.RootCause.Status, tc.wantStatus)
			}
		})
	}
}

func TestPostgresIdleDiagnosisConfirmsCategoryNotApplicationReason(t *testing.T) {
	diagnosis := buildPostgresDiagnosis(&chatContextData{Alert: longTransactionTestAlert(), Postgres: &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-pg-idle",
		Sessions: []PostgresSession{{
			SessionID: 42, SessionStatus: "idle in transaction", TransactionExecutionTime: 900,
			QueryID: "query-42", AppName: "payment-worker", WaitEventType: "Client", WaitEventName: "ClientRead",
			SQLOperation: "UPDATE", SQLSummary: "UPDATE orders SET status = ? WHERE id = ?",
		}},
		TopSQL: []PostgresTopSQL{
			{QueryID: "query-42", SQLOperation: "UPDATE", SQLSummary: "UPDATE orders SET status = ? WHERE id = ?"},
			{QueryID: "unrelated-query", SQLOperation: "SELECT", SQLSummary: "SELECT private_value"},
		},
	}})
	if diagnosis.RootCause.Status != "confirmed" || !strings.Contains(diagnosis.RootCause.Statement, "仍未定") {
		t.Fatalf("confirmed category must retain an undetermined application reason: %+v", diagnosis.RootCause)
	}
	if len(diagnosis.MissingEvidence) != 1 || diagnosis.MissingEvidence[0] != "application_logs" {
		t.Fatalf("application log requirement missing: %+v", diagnosis.MissingEvidence)
	}
	facts := postgresDiagnosisEvidenceLines(diagnosis)
	joined := strings.Join(facts, "\n")
	for _, expected := range []string{"不是锁等待", "UPDATE orders", "关联 Top SQL", "query-42"} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("diagnosis facts missing %q: %s", expected, joined)
		}
	}
	if strings.Contains(joined, "private_value") || strings.Contains(joined, "unrelated-query") {
		t.Fatalf("unrelated Top SQL entered diagnosis: %s", joined)
	}
}

func TestPostgresLockWithoutBlockedProcessDoesNotClaimBlocker(t *testing.T) {
	diagnosis := buildPostgresDiagnosis(&chatContextData{Alert: longTransactionTestAlert(), Postgres: &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-pg-lock",
		Sessions: []PostgresSession{{SessionID: 1, WaitEventType: "Lock"}},
	}})
	if diagnosis.RootCause.Code != "undetermined" || diagnosis.RootCause.Status != "undetermined" {
		t.Fatalf("lock wait without postgres_lock evidence must not be suspected: %+v", diagnosis.RootCause)
	}
	if strings.Contains(diagnosis.RootCause.Statement, "直接阻塞者") || strings.Contains(postgresDiagnosisSummary(diagnosis), "直接阻塞者") {
		t.Fatalf("lock statement must not invent a blocker: %+v", diagnosis.RootCause)
	}
}

func TestChatAnswerReplayPreservesDiagnosis(t *testing.T) {
	original := ChatAnswer{
		Summary: "test", Evidence: []string{}, Impact: []string{}, Recommendations: []string{},
		Uncertainties: []string{},
		Diagnosis: &ChatDiagnosis{
			Facts: []ChatDiagnosisFact{}, Hypotheses: []ChatHypothesis{}, MissingEvidence: []string{},
			RootCause: ChatRootCause{Status: "suspected", Code: "lock_wait", Statement: "lock", EvidenceIDs: []string{"ev-1"}},
		},
	}
	raw, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := parseChatAnswerForReplay(string(raw))
	if err != nil {
		t.Fatalf("parse replay: %v", err)
	}
	if replayed.Diagnosis == nil || replayed.Diagnosis.RootCause.Code != "lock_wait" || replayed.Diagnosis.Hypotheses == nil {
		t.Fatalf("diagnosis was not preserved: %+v", replayed.Diagnosis)
	}
}

func TestParseChatAnswerIgnoresModelProvidedDiagnosis(t *testing.T) {
	content := `{"summary":"model claim","diagnosis":{"facts":[],"root_cause":{"status":"confirmed","code":"idle_in_transaction","statement":"model confirmed","evidence_ids":[]},"hypotheses":[],"missing_evidence":[]}}`
	answer, err := parseChatAnswer(content)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if answer.Diagnosis != nil {
		t.Fatalf("model must not inject diagnosis: %+v", answer.Diagnosis)
	}
	replayed, err := parseChatAnswerForReplay(content)
	if err != nil {
		t.Fatalf("parse replay: %v", err)
	}
	if replayed.Diagnosis == nil || replayed.Diagnosis.RootCause.Status != "confirmed" {
		t.Fatalf("stored diagnosis was not preserved: %+v", replayed.Diagnosis)
	}
}

func TestBuildPostgresDiagnosisRequiresLongTransactionContext(t *testing.T) {
	data := &chatContextData{Postgres: &PostgresEvidenceResult{Status: EvidenceStatusError, Reason: "denied"}}
	if diagnosis := buildPostgresDiagnosis(data); diagnosis != nil {
		t.Fatalf("non long-transaction context must not inject diagnosis: %+v", diagnosis)
	}
	data.Alert = longTransactionTestAlert()
	diagnosis := buildPostgresDiagnosis(data)
	if diagnosis == nil || diagnosis.metricConfirmed {
		t.Fatalf("metric anomaly must not be invented: %+v", diagnosis)
	}
	if strings.Contains(postgresDiagnosisSummary(diagnosis), "指标异常已确认") {
		t.Fatalf("summary must not claim metric anomaly without metric evidence: %+v", diagnosis)
	}
}

func TestPostgresDiagnosisJSONUsesEmptyArrays(t *testing.T) {
	diagnosis := buildPostgresDiagnosis(&chatContextData{Alert: longTransactionTestAlert(), Postgres: &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-pg-1",
		Sessions: []PostgresSession{{SessionID: 1, SessionStatus: "active", TransactionExecutionTime: 60}},
	}})
	raw, err := json.Marshal(diagnosis)
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{`"hypotheses":[]`, `"missing_evidence":[]`} {
		if !strings.Contains(string(raw), fragment) {
			t.Fatalf("diagnosis JSON must use empty arrays instead of null: %s", raw)
		}
	}
}

func TestBuildPostgresDiagnosisFailureIsUndetermined(t *testing.T) {
	diagnosis := buildPostgresDiagnosis(&chatContextData{Alert: longTransactionTestAlert(), Postgres: &PostgresEvidenceResult{
		Status: EvidenceStatusPermissionDenied, Reason: "denied",
	}})
	if diagnosis.RootCause.Status != "undetermined" || len(diagnosis.Hypotheses) != 3 || len(diagnosis.MissingEvidence) == 0 {
		t.Fatalf("failed evidence must produce missing evidence and hypotheses: %+v", diagnosis)
	}
	if got := postgresDiagnosisSummary(diagnosis); got == "" || got == "疑似存在长事务未提交" {
		t.Fatalf("unexpected fallback summary: %q", got)
	}
}

func TestFinalizeApplicationLogEvidenceFailClosed(t *testing.T) {
	store := &fakePostgresEvidenceStore{appLogErr: errors.New("db down")}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 100}},
		ApplicationLogEvidence: &ApplicationLogEvidenceResult{
			Status:  EvidenceStatusOK,
			Entries: []ApplicationLogEntry{{Service: "svc", BodySummary: "x"}},
		},
	}, 0)
	// app log 是可选证据：持久化失败只影响自身，不污染 activity 主证据
	if out.Status != EvidenceStatusOK {
		t.Fatalf("activity must survive optional evidence failure: %+v", out)
	}
	appLog := out.ApplicationLogEvidence
	if appLog == nil || appLog.Status != EvidenceStatusError || appLog.EvidenceID != "" || appLog.Entries != nil {
		t.Fatalf("app log must fail closed: %+v", appLog)
	}
}

func TestFinalizeApplicationLogEvidencePersisted(t *testing.T) {
	store := &fakePostgresEvidenceStore{}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 100}},
		ApplicationLogEvidence: &ApplicationLogEvidenceResult{
			Status:  EvidenceStatusOK,
			Entries: []ApplicationLogEntry{{Service: "svc", BodySummary: "x"}},
		},
	}, 0)
	appLog := out.ApplicationLogEvidence
	if appLog == nil || appLog.Status != EvidenceStatusOK || appLog.EvidenceID == "" || len(appLog.Entries) != 1 {
		t.Fatalf("app log must persist with evidence id: %+v", appLog)
	}
	if store.savedAppLog == nil || store.appLogCalls != 1 {
		t.Fatalf("snapshot store must be called once: %+v", store)
	}
}

func TestMissingApplicationLogsOnlyWhenAbsent(t *testing.T) {
	// 证据 ok 时不再把 application_logs 列入缺失
	evidence := &PostgresEvidenceResult{
		Status:     EvidenceStatusOK,
		EvidenceID: "ev-act",
		Sessions:   []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 100}},
		ApplicationLogEvidence: &ApplicationLogEvidenceResult{
			Status: EvidenceStatusOK, EvidenceID: "ev-app",
			Entries: []ApplicationLogEntry{{Service: "svc"}},
		},
	}
	// 结构重构保真：集成级验证——有条目的 ok 应用日志不得列入缺失
	//（直调 classify 不再追加缺失证据，单测须走装配路径才有行为价值）。
	diagnosis := buildPostgresDiagnosis(&chatContextData{Alert: longTransactionTestAlert(), Postgres: evidence})
	if diagnosis == nil {
		t.Fatalf("diagnosis must build for idle-in-transaction fixture")
	}
	for _, missing := range diagnosis.MissingEvidence {
		if missing == "application_logs" {
			t.Fatalf("application_logs must not be missing when evidence ok: %+v", diagnosis.MissingEvidence)
		}
	}
}

func TestFinalizeApplicationLogEvidenceNonOKHasNoDanglingEvidenceID(t *testing.T) {
	store := &fakePostgresEvidenceStore{}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: []PostgresSession{{SessionID: 1}},
		ApplicationLogEvidence: &ApplicationLogEvidenceResult{
			Status: EvidenceStatusPermissionDenied, EvidenceID: "ev-unpersisted", Reason: "denied",
		},
	}, 0)
	appLog := out.ApplicationLogEvidence
	if appLog == nil || appLog.EvidenceID != "" {
		t.Fatalf("non-ok application log must not expose an unpersisted evidence id: %+v", appLog)
	}
	if store.appLogCalls != 0 {
		t.Fatalf("non-ok application log must not be persisted as evidence: calls=%d", store.appLogCalls)
	}
}

func TestFinalizeApplicationLogEvidenceTruncatesToPayloadBudget(t *testing.T) {
	store := &fakePostgresEvidenceStore{}
	entries := make([]ApplicationLogEntry, 20)
	for i := range entries {
		entries[i] = ApplicationLogEntry{Service: "svc", Severity: "ERROR", BodySummary: strings.Repeat("x", 120)}
	}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: []PostgresSession{{SessionID: 1}},
		ApplicationLogEvidence: &ApplicationLogEvidenceResult{
			Status: EvidenceStatusOK, Entries: entries,
		},
	}, 1200)
	appLog := out.ApplicationLogEvidence
	if appLog == nil || appLog.Status != EvidenceStatusOK || !appLog.Truncated {
		t.Fatalf("over-budget application log must be truncated: %+v", appLog)
	}
	if appLog.OriginalCount != 20 || appLog.RetainedCount != len(appLog.Entries) || appLog.RetainedCount >= appLog.OriginalCount {
		t.Fatalf("truncation counts invalid: %+v", appLog)
	}
	if store.savedAppLog == nil || len(store.savedAppLog.Entries) != len(appLog.Entries) {
		t.Fatalf("persisted payload must match finalized entries: %+v", store.savedAppLog)
	}
}

func TestAggregatePostgresTopSQLKeepsHashTopN(t *testing.T) {
	rows := []PostgresTopSQL{
		{SampleTime: "2026-01-01 10:00:00", Count: 2, QueryID: "q-a", SQLHash: "sql:aaa", SQLOperation: "SET", SQLSummary: "SET statement_timeout = ?"},
		{SampleTime: "2026-01-01 10:01:00", Count: 3, QueryID: "q-a", SQLHash: "sql:aaa", SQLOperation: "SET", SQLSummary: "SET statement_timeout = ?"},
		{SampleTime: "2026-01-01 10:00:30", Count: 4, QueryID: "q-b", SQLHash: "sql:bbb", SQLOperation: "UPDATE", SQLSummary: "UPDATE orders SET status = ?"},
		{SampleTime: "2026-01-01 10:00:40", Count: 1, QueryID: "q-c", SQLHash: "sql:ccc", SQLOperation: "SELECT", SQLSummary: "SELECT * FROM t"},
	}
	got := aggregatePostgresTopSQL(rows, 2)
	if len(got) != 2 {
		t.Fatalf("top N size wrong: %+v", got)
	}
	if got[0].SQLHash != "sql:aaa" || got[0].Count != 5 || got[0].SampleTime != "2026-01-01 10:01:00" {
		t.Fatalf("hash aggregation wrong: %+v", got[0])
	}
	if got[1].SQLHash != "sql:bbb" || got[1].Count != 4 {
		t.Fatalf("top N ordering wrong: %+v", got)
	}
}

func TestFinalizePostgresEvidenceTruncationKeepsIndependentDimensions(t *testing.T) {
	topSQL := make([]PostgresTopSQL, 0, 24)
	for i := 0; i < 12; i++ {
		topSQL = append(topSQL,
			PostgresTopSQL{SampleTime: "2026-01-01 10:00:00", Count: 2, QueryID: "q-a", SQLHash: "sql:aaa", SQLOperation: "SET", SQLSummary: "SET statement_timeout = ?"},
			PostgresTopSQL{SampleTime: "2026-01-01 10:01:00", Count: 1, QueryID: "q-b", SQLHash: "sql:bbb", SQLOperation: "UPDATE", SQLSummary: "UPDATE orders SET status = ?"},
		)
	}
	sessions := make([]PostgresSession, 20)
	for i := range sessions {
		sessions[i] = PostgresSession{SessionID: int32(i + 1), AppName: "jgcloud-usage", QueryID: "q-a", SQLSummary: "SET statement_timeout = ?"}
	}
	store := &fakePostgresEvidenceStore{}
	capped := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status: EvidenceStatusOK, Sessions: sessions, TopSQL: topSQL,
		WaitEvents: []PostgresWaitEvent{{WaitEventType: "Lock", WaitEventName: "transactionid", Count: 2}},
	}, 2048)
	if capped.Status != EvidenceStatusOK || !capped.Truncated || capped.Reason != "truncated" {
		t.Fatalf("truncation marker missing: %+v", capped)
	}
	if len(capped.TopSQL) != 0 || len(capped.WaitEvents) != 0 {
		t.Fatalf("v2 activity payload must not embed dimension rows: %+v", capped)
	}
	top := capped.TopSQLEntries()
	if len(top) != 2 || top[0].SQLHash != "sql:aaa" || top[0].Count != 24 {
		t.Fatalf("top sql independent snapshot was not aggregated/retained: %+v", top)
	}
	if len(capped.WaitEventEntries()) != 1 {
		t.Fatalf("wait events independent snapshot was cleared by session truncation: %+v", capped.WaitEventEvidence)
	}
	if store.savedTopSQL == nil || store.savedWaitEvents == nil || store.topSQLCalls != 1 || store.waitEventCalls != 1 {
		t.Fatalf("dimension snapshots must persist independently: top=%+v wait=%+v", store.savedTopSQL, store.savedWaitEvents)
	}
}

func TestEmptyApplicationLogEvidenceIsStillMissingForRootCause(t *testing.T) {
	evidence := &PostgresEvidenceResult{
		Status:     EvidenceStatusOK,
		EvidenceID: "ev-act",
		Sessions:   []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 100}},
		ApplicationLogEvidence: &ApplicationLogEvidenceResult{
			Status: EvidenceStatusOK, EvidenceID: "ev-app", Entries: []ApplicationLogEntry{},
			Limitations: []string{"no_entries_for_exact_service_candidates"},
			Query:       &ApplicationLogQueryContext{ServiceCandidates: []string{"jgcloud-usage", "worker"}},
		},
	}
	// 结构重构保真：缺失证据不再由 classify 内部追加，而是装配层
	// 经 pglongtx.MissingEvidence 单点派生——此处改经 buildPostgresDiagnosis
	// 集成验证同一行为契约（零条目的 ok 应用日志仍算根因缺失）。
	diagnosis := buildPostgresDiagnosis(&chatContextData{Alert: longTransactionTestAlert(), Postgres: evidence})
	if diagnosis == nil {
		t.Fatalf("diagnosis must build for idle-in-transaction fixture")
	}
	found := false
	for _, missing := range diagnosis.MissingEvidence {
		if missing == "application_logs" {
			found = true
		}
	}
	if !found {
		t.Fatalf("zero-entry application log evidence must remain missing for root cause: %+v", diagnosis.MissingEvidence)
	}
	coverage := evaluatePostgresLongTransactionProfile(&chatContextData{Alert: longTransactionTestAlert(), Postgres: evidence})
	var item *EvidenceCoverageItem
	for i := range coverage.Items {
		if coverage.Items[i].Evidence == "application_logs" {
			item = &coverage.Items[i]
		}
	}
	if item == nil || item.Status != EvidenceCoverageOptional || item.EvidenceID != "ev-app" || !strings.Contains(item.Reason, "jgcloud-usage") {
		t.Fatalf("empty application log coverage must expose exact-candidate miss: %+v", item)
	}
}

func TestPostgresIdleFallbackRecommendationIncludesStatementTimeoutCheck(t *testing.T) {
	diagnosis := buildPostgresDiagnosis(&chatContextData{Alert: longTransactionTestAlert(), Postgres: &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-pg-idle-timeout",
		Sessions: []PostgresSession{{
			SessionID: 42, SessionStatus: "idle in transaction", TransactionExecutionTime: 1760,
			QueryID: "175934791262514798", AppName: "jgcloud-usage", DatabaseName: "DO",
			SQLSummary: "SET statement_timeout = ?",
		}},
	}})
	if diagnosis == nil || diagnosis.RootCause.Code != "idle_in_transaction" {
		t.Fatalf("unexpected diagnosis: %+v", diagnosis)
	}
	summary := postgresDiagnosisSummary(diagnosis)
	for _, expected := range []string{"1/1", "1760 秒", "jgcloud-usage", "SET statement_timeout = ?", "175934791262514798"} {
		if !strings.Contains(summary, expected) {
			t.Fatalf("fallback summary missing %q: %q", expected, summary)
		}
	}
	joined := ""
	for _, recommendation := range postgresDiagnosisRecommendations(diagnosis) {
		joined += recommendation + " "
	}
	for _, expected := range []string{"autoCommit", "提交/回滚", "连接归还", "statement_timeout 的设置位置"} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("fallback recommendations missing %q: %s", expected, joined)
		}
	}
}

func TestFinalizeTraceEvidenceFailClosed(t *testing.T) {
	store := &fakePostgresEvidenceStore{traceErr: errors.New("db down")}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 100}},
		TraceEvidence: &TraceEvidenceResult{
			Status: EvidenceStatusOK,
			Spans:  []TraceDBSpan{{TraceID: "tr-1", SpanID: "span-db"}},
		},
	}, 0)
	// trace 是可选证据：持久化失败只影响自身，不污染 activity 主证据
	if out.Status != EvidenceStatusOK {
		t.Fatalf("activity must survive optional evidence failure: %+v", out)
	}
	trace := out.TraceEvidence
	if trace == nil || trace.Status != EvidenceStatusError || trace.EvidenceID != "" || trace.Spans != nil {
		t.Fatalf("trace evidence must fail closed: %+v", trace)
	}
}

func TestFinalizeTraceEvidencePersistedWithSourceLink(t *testing.T) {
	store := &fakePostgresEvidenceStore{}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 100}},
		TraceEvidence: &TraceEvidenceResult{
			Status: EvidenceStatusOK,
			Spans:  []TraceDBSpan{{TraceID: "tr-1", SpanID: "span-db", Corroboration: "k8s_attributes"}},
		},
	}, 0)
	trace := out.TraceEvidence
	if trace == nil || trace.Status != EvidenceStatusOK || trace.EvidenceID == "" || len(trace.Spans) != 1 {
		t.Fatalf("trace evidence must persist with evidence id: %+v", trace)
	}
	// trace 是 activity 的派生证据：与 workload_resolution 同一 source 锚点口径。
	if trace.SourceEvidenceID != out.EvidenceID {
		t.Fatalf("trace must link back to the activity snapshot: source=%q activity=%q", trace.SourceEvidenceID, out.EvidenceID)
	}
	if store.savedTrace == nil || store.traceCalls != 1 {
		t.Fatalf("snapshot store must be called once: %+v", store)
	}
}

func TestMissingApplicationLogsSuppressedByTraceHits(t *testing.T) {
	// 二选一组语义：trace 命中本实例 db span 时 application_logs 不再列为缺失。
	evidence := &PostgresEvidenceResult{
		Status:     EvidenceStatusOK,
		EvidenceID: "ev-act",
		Sessions:   []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 100}},
		TraceEvidence: &TraceEvidenceResult{
			Status: EvidenceStatusOK, EvidenceID: "ev-tr",
			Spans: []TraceDBSpan{{TraceID: "tr-1", SpanID: "span-db"}},
		},
	}
	diagnosis := buildPostgresDiagnosis(&chatContextData{Alert: longTransactionTestAlert(), Postgres: evidence})
	if diagnosis == nil {
		t.Fatalf("diagnosis must build for idle-in-transaction fixture")
	}
	for _, missing := range diagnosis.MissingEvidence {
		if missing == "application_logs" {
			t.Fatalf("application_logs must not be missing when trace hits exist: %+v", diagnosis.MissingEvidence)
		}
	}
	// trace ok 但 0 命中时仍视为未覆盖：缺失保留。
	evidence.TraceEvidence.Spans = nil
	diagnosis = buildPostgresDiagnosis(&chatContextData{Alert: longTransactionTestAlert(), Postgres: evidence})
	found := false
	for _, missing := range diagnosis.MissingEvidence {
		if missing == "application_logs" {
			found = true
		}
	}
	if !found {
		t.Fatalf("zero hit trace must not suppress the missing entry: %+v", diagnosis.MissingEvidence)
	}
}

func TestTraceEvidenceEnvelopePresent(t *testing.T) {
	evidence := &PostgresEvidenceResult{
		Status: EvidenceStatusOK, EvidenceID: "ev-act", ResourceID: "res-1",
		TraceEvidence: &TraceEvidenceResult{
			Status: EvidenceStatusOK, EvidenceID: "ev-tr", ResourceID: "res-1",
			WindowStart: 1, WindowEnd: 2, CollectedAt: 3,
		},
	}
	envelopes := envelopesFromPostgresEvidence(evidence)
	var found *EvidenceEnvelope
	for i := range envelopes {
		if envelopes[i].Type == "trace" {
			found = &envelopes[i]
		}
	}
	if found == nil {
		t.Fatalf("trace envelope missing: %+v", envelopes)
	}
	if found.EvidenceID != "ev-tr" || found.Subject != "res-1" || found.WindowStart != 1 || found.CollectedAt != 3 {
		t.Fatalf("trace envelope fields wrong: %+v", found)
	}
}

func TestFinalizeK8sWorkloadEventsEvidenceFailClosed(t *testing.T) {
	store := &fakePostgresEvidenceStore{k8sEventsErr: errors.New("db down")}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 100}},
		K8sWorkloadEventsEvidence: &K8sWorkloadEventsResult{
			Status: EvidenceStatusOK,
			Workloads: []K8sWorkloadEventsWorkload{{
				Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage", Status: "ok",
				Events: []K8sWorkloadEvent{{Type: "Warning", Reason: "BackOff"}},
			}},
		},
	}, 0)
	if out.Status != EvidenceStatusOK {
		t.Fatalf("activity must survive optional evidence failure: %+v", out)
	}
	k8sEvents := out.K8sWorkloadEventsEvidence
	if k8sEvents == nil || k8sEvents.Status != EvidenceStatusError || k8sEvents.EvidenceID != "" || k8sEvents.Workloads != nil {
		t.Fatalf("k8s workload events evidence must fail closed: %+v", k8sEvents)
	}
}

func TestFinalizeK8sWorkloadEventsEvidencePersistedWithSourceLink(t *testing.T) {
	store := &fakePostgresEvidenceStore{}
	out := finalizePostgresEvidence(context.Background(), store, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 100}},
		K8sWorkloadEventsEvidence: &K8sWorkloadEventsResult{
			Status: EvidenceStatusOK,
			Workloads: []K8sWorkloadEventsWorkload{{
				Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage", Status: "ok", EventsTotal: 1,
				Events:    []K8sWorkloadEvent{{Type: "Warning", Reason: "BackOff", Attribution: "pod"}},
				Revisions: []K8sRolloutRevision{{ReplicaSetName: "usage-7d9f", Revision: "7", Active: true, InWindow: true}},
			}},
		},
	}, 0)
	k8sEvents := out.K8sWorkloadEventsEvidence
	if k8sEvents == nil || k8sEvents.Status != EvidenceStatusOK || k8sEvents.EvidenceID == "" || len(k8sEvents.Workloads) != 1 {
		t.Fatalf("k8s workload events evidence must persist with evidence id: %+v", k8sEvents)
	}
	if k8sEvents.SourceEvidenceID != out.EvidenceID {
		t.Fatalf("must link back to the activity snapshot: source=%q activity=%q", k8sEvents.SourceEvidenceID, out.EvidenceID)
	}
	if store.savedK8sEvents == nil || store.k8sEventsCalls != 1 {
		t.Fatalf("snapshot store must be called once: %+v", store)
	}
	// 非 ok 状态定稿不进 payload：skipped 证据不得携带分节数据与 evidence_id。
	out = finalizePostgresEvidence(context.Background(), &fakePostgresEvidenceStore{}, PostgresEvidenceQuery{}, &PostgresEvidenceResult{
		Status:   EvidenceStatusOK,
		Sessions: []PostgresSession{{SessionID: 1, SessionStatus: "idle in transaction", TransactionExecutionTime: 100}},
		K8sWorkloadEventsEvidence: &K8sWorkloadEventsResult{
			Status: EvidenceStatusSkipped, Reason: "no workload-level resolutions",
			Workloads: []K8sWorkloadEventsWorkload{{Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage"}},
		},
	}, 0)
	skipped := out.K8sWorkloadEventsEvidence
	if skipped == nil || skipped.Status != EvidenceStatusSkipped || skipped.EvidenceID != "" || skipped.Workloads != nil {
		t.Fatalf("non-ok evidence carries no payload or dangling id: %+v", skipped)
	}
}
