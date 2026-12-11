package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	httpx "github.com/734965549/aiops/pkg/transport/http"
)

type captureSnapshotRepository struct {
	ref *obsdomain.EvidenceRef
}

func (c *captureSnapshotRepository) SaveSnapshot(_ context.Context, ref *obsdomain.EvidenceRef) error {
	c.ref = ref
	return nil
}

func TestSnapshotStorePersistsPostgresPayload(t *testing.T) {
	repo := &captureSnapshotRepository{}
	store := NewSnapshotStore(repo)
	evidence := &aiapp.PostgresEvidenceResult{
		Status: aiapp.EvidenceStatusOK, EvidenceID: "ev-pg-1", SchemaVersion: aiapp.PostgresEvidenceSchemaV1,
		Provider: "huawei_cloud", InstanceID: "instance-1", CollectedAt: 1700003700,
		OriginalCount: 1, RetainedCount: 1,
		Sessions: []aiapp.PostgresSession{{SessionID: 42, SessionStatus: "idle in transaction", QueryID: "query-42", SQLHash: "sql:abc"}},
	}
	query := aiapp.PostgresEvidenceQuery{AccountID: "acc-1", Region: "cn-north-4", ProjectID: "p-1", InstanceID: "instance-1", From: 1700000000, To: 1700003600, Limit: 300}
	if err := store.SavePostgres(context.Background(), query, evidence); err != nil {
		t.Fatalf("save postgres snapshot: %v", err)
	}
	ref := repo.ref
	if ref == nil || ref.EvidenceType != "postgres_activity" || ref.CloudResourceID != "instance-1" {
		t.Fatalf("unexpected postgres evidence ref: %+v", ref)
	}
	if ref.PayloadHash != obsapp.HashPayload(ref.Payload) {
		t.Fatal("postgres payload hash mismatch")
	}
	var decoded aiapp.PostgresEvidenceResult
	if err := json.Unmarshal(ref.Payload, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Sessions) != 1 || decoded.Sessions[0].QueryID != "query-42" || decoded.Sessions[0].SQLHash != "sql:abc" {
		t.Fatalf("unexpected postgres payload: %+v", decoded)
	}
}

func TestSnapshotStorePersistsExactPayloadAndHash(t *testing.T) {
	repo := &captureSnapshotRepository{}
	store := NewSnapshotStore(repo)
	evidence := &aiapp.MetricEvidenceResult{
		Status: aiapp.EvidenceStatusOK, EvidenceID: "ev-1", SchemaVersion: obsapp.MetricEvidenceSchemaV1,
		Provider: "huawei_cloud", ResourceID: "res-1", CloudResourceID: "ecs-1",
		WindowStart: 1700000000, WindowEnd: 1700003600, CollectedAt: 1700003700,
		Period: 60, Aggregator: "average", OriginalCount: 1, RetainedCount: 1,
		Metrics: []aiapp.MetricEvidence{{
			Metric: "cpu_util", EvidenceID: "ev-1", Points: [][2]float64{{1700000000, 90}},
		}},
	}
	query := evidenceQuery()
	query.ResourceID = "res-1"
	ctx := httpx.ContextWithTraceID(context.Background(), "trace-1")
	if err := store.Save(ctx, query, evidence); err != nil {
		t.Fatalf("save snapshot: %v", err)
	}
	ref := repo.ref
	if ref == nil || ref.Status != aiapp.EvidenceStatusOK || ref.TraceID != "trace-1" {
		t.Fatalf("unexpected snapshot ref: %+v", ref)
	}
	if ref.PayloadHash != obsapp.HashPayload(ref.Payload) {
		t.Fatal("payload hash does not match persisted payload")
	}
	var decoded aiapp.MetricEvidenceResult
	if err := json.Unmarshal(ref.Payload, &decoded); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	want := *evidence
	want.TraceID = "trace-1"
	if !reflect.DeepEqual(&decoded, &want) {
		t.Fatalf("payload differs from model evidence:\nstored=%+v\nmodel=%+v", &decoded, &want)
	}
	var canonical any
	if err := json.Unmarshal(ref.Payload, &canonical); err != nil {
		t.Fatal(err)
	}
	canonicalRaw, err := json.Marshal(canonical)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ref.Payload, canonicalRaw) {
		t.Fatal("stored payload is not canonical JSON")
	}
	if ref.QueryParams["metric"] != "cpu_util" || ref.QueryHash == "" || ref.OriginalCount == nil || *ref.OriginalCount != 1 {
		t.Fatalf("unexpected query metadata: %+v", ref)
	}
}

func TestSnapshotStorePersistsPostgresLockPayload(t *testing.T) {
	repo := &captureSnapshotRepository{}
	store := NewSnapshotStore(repo)
	evidence := &aiapp.PostgresLockEvidenceResult{
		Status: aiapp.EvidenceStatusOK, EvidenceID: "ev-lock-1", SchemaVersion: aiapp.PostgresLockEvidenceSchemaV1,
		Provider: "huawei_cloud", InstanceID: "instance-1", CollectedAt: 1700003700,
		WindowStart: 1700000000, WindowEnd: 1700003600, OriginalCount: 1, RetainedCount: 1,
		SourceEvidenceID: "ev-pg-1", CollectionSource: "rds_history_sessions.blocked_process_id",
		Limitations: []string{"lock_mode_object_not_returned_by_rds_history_api"},
		Edges: []aiapp.PostgresLockEdge{{
			SampleTime: "2026-05-05 10:00:00",
			Blocked:    aiapp.PostgresLockParty{PID: 101, Captured: true},
			Blocking:   aiapp.PostgresLockParty{PID: 102, Captured: true, QueryID: "q-blocking"},
		}},
	}
	query := aiapp.PostgresEvidenceQuery{AccountID: "acc-1", Region: "cn-north-4", ProjectID: "p-1", InstanceID: "instance-1", From: 1700000000, To: 1700003600, Limit: 300}
	if err := store.SavePostgresLock(context.Background(), query, evidence); err != nil {
		t.Fatalf("save postgres lock snapshot: %v", err)
	}
	ref := repo.ref
	if ref == nil || ref.EvidenceType != "postgres_lock" || ref.Collector != aiapp.PostgresLockEvidenceSchemaV1 || ref.QueryType != "postgres_lock" {
		t.Fatalf("unexpected postgres lock evidence ref: %+v", ref)
	}
	if _, ok := ref.QueryParams["source_evidence_id"]; ok {
		t.Fatalf("source evidence provenance belongs in payload/summary, not query params: %+v", ref.QueryParams)
	}
	if ref.Summary["source_evidence_id"] != "ev-pg-1" {
		t.Fatalf("lock provenance missing from summary: %+v", ref.Summary)
	}
	if ref.PayloadHash != obsapp.HashPayload(ref.Payload) {
		t.Fatal("postgres lock payload hash mismatch")
	}
	var decoded aiapp.PostgresLockEvidenceResult
	if err := json.Unmarshal(ref.Payload, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Edges) != 1 || decoded.Edges[0].Blocking.PID != 102 || decoded.SourceEvidenceID != "ev-pg-1" {
		t.Fatalf("unexpected postgres lock payload: %+v", decoded)
	}
}

func TestSnapshotStorePersistsPostgresDimensionPayloads(t *testing.T) {
	repo := &captureSnapshotRepository{}
	store := NewSnapshotStore(repo)
	query := aiapp.PostgresEvidenceQuery{AccountID: "acc-1", Region: "cn-north-4", ProjectID: "p-1", InstanceID: "instance-1", From: 1700000000, To: 1700003600, Limit: 2000}
	topSQL := &aiapp.PostgresTopSQLEvidenceResult{
		Status: aiapp.EvidenceStatusOK, EvidenceID: "ev-top-1", SchemaVersion: aiapp.PostgresTopSQLEvidenceSchemaV1,
		Provider: "huawei_cloud", InstanceID: "instance-1", CollectedAt: 1700003700,
		WindowStart: 1700000000, WindowEnd: 1700003600, SourceEvidenceID: "ev-pg-1", CollectionSource: "rds_history_top_sql_api",
		OriginalCount: 2, RetainedCount: 1,
		TopSQL: []aiapp.PostgresTopSQL{{QueryID: "q-1", SQLHash: "sql:abc", Count: 12}},
	}
	if err := store.SavePostgresTopSQL(context.Background(), query, topSQL); err != nil {
		t.Fatalf("save top sql snapshot: %v", err)
	}
	if repo.ref == nil || repo.ref.EvidenceType != "postgres_top_sql" || repo.ref.Collector != aiapp.PostgresTopSQLEvidenceSchemaV1 || repo.ref.QueryType != "postgres_top_sql" {
		t.Fatalf("unexpected top sql ref: %+v", repo.ref)
	}
	var decodedTop aiapp.PostgresTopSQLEvidenceResult
	if err := json.Unmarshal(repo.ref.Payload, &decodedTop); err != nil || len(decodedTop.TopSQL) != 1 || decodedTop.TopSQL[0].QueryID != "q-1" {
		t.Fatalf("unexpected top sql payload: err=%v payload=%+v", err, decodedTop)
	}

	waitEvents := &aiapp.PostgresWaitEventEvidenceResult{
		Status: aiapp.EvidenceStatusOK, EvidenceID: "ev-wait-1", SchemaVersion: aiapp.PostgresWaitEventEvidenceSchemaV1,
		Provider: "huawei_cloud", InstanceID: "instance-1", CollectedAt: 1700003700,
		WindowStart: 1700000000, WindowEnd: 1700003600, SourceEvidenceID: "ev-pg-1", CollectionSource: "rds_history_wait_events_api",
		OriginalCount: 1, RetainedCount: 1,
		WaitEvents: []aiapp.PostgresWaitEvent{{WaitEventType: "IO", WaitEventName: "DataFileRead", Count: 3}},
	}
	if err := store.SavePostgresWaitEvents(context.Background(), query, waitEvents); err != nil {
		t.Fatalf("save wait events snapshot: %v", err)
	}
	if repo.ref == nil || repo.ref.EvidenceType != "postgres_wait_events" || repo.ref.Collector != aiapp.PostgresWaitEventEvidenceSchemaV1 || repo.ref.QueryType != "postgres_wait_events" {
		t.Fatalf("unexpected wait events ref: %+v", repo.ref)
	}
	var decodedWait aiapp.PostgresWaitEventEvidenceResult
	if err := json.Unmarshal(repo.ref.Payload, &decodedWait); err != nil || len(decodedWait.WaitEvents) != 1 || decodedWait.WaitEvents[0].WaitEventName != "DataFileRead" {
		t.Fatalf("unexpected wait events payload: err=%v payload=%+v", err, decodedWait)
	}
}

func TestSnapshotStorePersistsApplicationLogWithBackendAccountLineage(t *testing.T) {
	repo := &captureSnapshotRepository{}
	store := NewSnapshotStore(repo)
	evidence := &aiapp.ApplicationLogEvidenceResult{
		Status: aiapp.EvidenceStatusOK, EvidenceID: "ev-app-1", SchemaVersion: aiapp.ApplicationLogEvidenceSchemaVersion,
		Provider: "signoz", AccountID: "acc-signoz", ResourceID: "res-1", CollectedAt: 1700003700,
		WindowStart: 1700000000, WindowEnd: 1700003600, OriginalCount: 1, RetainedCount: 1,
		Entries: []aiapp.ApplicationLogEntry{{Service: "svc", Severity: "ERROR", BodySummary: "x"}},
		Query:   &aiapp.ApplicationLogQueryContext{ServiceCandidates: []string{"svc"}, BackendProvider: "signoz", BackendAccountID: "acc-signoz"},
	}
	query := aiapp.PostgresEvidenceQuery{AccountID: "acc-rds", Region: "cn-north-4", ProjectID: "p-1", InstanceID: "instance-1", From: 1700000000, To: 1700003600, Limit: 300}
	if err := store.SaveApplicationLog(context.Background(), query, evidence); err != nil {
		t.Fatalf("save application log snapshot: %v", err)
	}
	ref := repo.ref
	if ref == nil || ref.AccountID != "acc-signoz" || ref.Provider != "signoz" || ref.EvidenceType != "application_log" {
		t.Fatalf("application log must be attributed to its log backend account: %+v", ref)
	}
	if ref.QueryParams["account_id"] != "acc-signoz" || ref.QueryParams["postgres_account_id"] != "acc-rds" {
		t.Fatalf("query lineage missing backend/postgres account separation: %+v", ref.QueryParams)
	}
}

type capturePostgresObserver struct {
	calls int
	err   error
}

func (o *capturePostgresObserver) ObservePostgresEvidence(context.Context, aiapp.PostgresEvidenceQuery, *aiapp.PostgresEvidenceResult) error {
	o.calls++
	return o.err
}

func TestSnapshotStorePostgresObserverSuccessOnlyAndBestEffort(t *testing.T) {
	repo := &captureSnapshotRepository{}
	store := NewSnapshotStore(repo)
	observer := &capturePostgresObserver{}
	store.SetPostgresEvidenceObserver(observer)
	query := aiapp.PostgresEvidenceQuery{AccountID: "acc-1", Region: "cn-north-4", InstanceID: "instance-1"}
	evidence := &aiapp.PostgresEvidenceResult{Status: aiapp.EvidenceStatusOK, EvidenceID: "ev-ok", CollectedAt: 1700003700}
	if err := store.SavePostgres(context.Background(), query, evidence); err != nil {
		t.Fatalf("save success evidence: %v", err)
	}
	if observer.calls != 1 {
		t.Fatalf("observer calls=%d", observer.calls)
	}

	evidence = &aiapp.PostgresEvidenceResult{Status: aiapp.EvidenceStatusError, EvidenceID: "ev-error", CollectedAt: 1700003700}
	if err := store.SavePostgres(context.Background(), query, evidence); err != nil {
		t.Fatalf("save failed evidence snapshot: %v", err)
	}
	if observer.calls != 1 {
		t.Fatalf("error evidence must not trigger observer, calls=%d", observer.calls)
	}

	observer.err = errTestObserver
	evidence = &aiapp.PostgresEvidenceResult{Status: aiapp.EvidenceStatusOK, EvidenceID: "ev-ok-2", CollectedAt: 1700003700}
	if err := store.SavePostgres(context.Background(), query, evidence); err != nil {
		t.Fatalf("observer failure must be best effort: %v", err)
	}
	if observer.calls != 2 {
		t.Fatalf("observer calls=%d", observer.calls)
	}
}

var errTestObserver = errors.New("observer failed")
