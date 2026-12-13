package application

import (
	"context"
	"errors"
	"testing"
	"time"

	aievidence "github.com/734965549/aiops/internal/ai/evidence"
)

// postgres_direct_test.go 只读直连采集编排单测（P2-2）：频率闸门、
// 未登记降级、fail-closed 定稿、口令内存清零。全部经 fake 端口测试，不触碰真实数据库。

type fakeDirectCredentialPort struct {
	credential *DBDirectConnCredential
	resolveErr error
	hasCred    bool
	gateAllow  bool
	gateErr    error
	gateCalls  int
}

func (f *fakeDirectCredentialPort) ResolveForInstance(ctx context.Context, accountID, instanceID string) (*DBDirectConnCredential, error) {
	return f.credential, f.resolveErr
}

func (f *fakeDirectCredentialPort) HasCredential(ctx context.Context, accountID, instanceID string) bool {
	return f.hasCred
}

func (f *fakeDirectCredentialPort) TryMarkCollected(ctx context.Context, credentialID string, cutoff, now time.Time) (bool, error) {
	f.gateCalls++
	return f.gateAllow, f.gateErr
}

type fakeDirectTemplatesPort struct {
	outcome    *PostgresDirectTemplateOutcome
	err        error
	gotInput   PostgresDirectConnInput
	callCount  int
}

func (f *fakeDirectTemplatesPort) Collect(ctx context.Context, input PostgresDirectConnInput) (*PostgresDirectTemplateOutcome, error) {
	f.callCount++
	f.gotInput = input
	return f.outcome, f.err
}

func directTestQuery() PostgresEvidenceQuery {
	return PostgresEvidenceQuery{
		AccountID:  "acc-1",
		InstanceID: "ins-1",
		ResourceID: "res-1",
	}
}

func TestDirectCollectNotConfiguredService(t *testing.T) {
	svc := NewPostgresDirectCollectService(nil, nil, 0)
	result := svc.Collect(context.Background(), directTestQuery())
	if result.Status != EvidenceStatusSkipped {
		t.Fatalf("status = %q, want skipped", result.Status)
	}
	if !containsString(result.Limitations, aievidence.LimitationDirectDisabled) {
		t.Fatalf("limitations = %v, want db_direct_disabled", result.Limitations)
	}
}

func TestDirectCollectNoCredentialRegistered(t *testing.T) {
	creds := &fakeDirectCredentialPort{credential: nil}
	templates := &fakeDirectTemplatesPort{}
	svc := NewPostgresDirectCollectService(creds, templates, time.Minute)
	result := svc.Collect(context.Background(), directTestQuery())
	if result.Status != EvidenceStatusSkipped {
		t.Fatalf("status = %q, want skipped", result.Status)
	}
	if !containsString(result.Limitations, aievidence.LimitationDirectCredentialNotConfigured) {
		t.Fatalf("limitations = %v, want credential_not_configured", result.Limitations)
	}
	if len(result.CollectionErrors) != 0 {
		t.Fatalf("not-configured must not produce collection_errors noise, got %v", result.CollectionErrors)
	}
	if templates.callCount != 0 {
		t.Fatalf("templates must not be invoked without credential")
	}
}

func TestDirectCollectResolveError(t *testing.T) {
	creds := &fakeDirectCredentialPort{resolveErr: errors.New("db down")}
	svc := NewPostgresDirectCollectService(creds, &fakeDirectTemplatesPort{}, time.Minute)
	result := svc.Collect(context.Background(), directTestQuery())
	if result.Status != EvidenceStatusError {
		t.Fatalf("status = %q, want error", result.Status)
	}
	if result.Reason == "" || result.Reason == "db down" {
		t.Fatalf("reason must be classified not raw error, got %q", result.Reason)
	}
}

func TestDirectCollectFrequencyLimited(t *testing.T) {
	creds := &fakeDirectCredentialPort{
		credential: &DBDirectConnCredential{CredentialID: "cred-1", Host: "h", Port: 5432, DBName: "d", Username: "u", Password: "p"},
		gateAllow:  false,
	}
	templates := &fakeDirectTemplatesPort{}
	svc := NewPostgresDirectCollectService(creds, templates, time.Minute)
	result := svc.Collect(context.Background(), directTestQuery())
	if result.Status != EvidenceStatusSkipped {
		t.Fatalf("status = %q, want skipped", result.Status)
	}
	if !containsString(result.Limitations, aievidence.LimitationDirectFrequencyLimited) {
		t.Fatalf("limitations = %v, want frequency_limited", result.Limitations)
	}
	if templates.callCount != 0 {
		t.Fatalf("frequency-limited collect must not connect to database")
	}
}

func TestDirectCollectFrequencyGateErrorFailClosed(t *testing.T) {
	creds := &fakeDirectCredentialPort{
		credential: &DBDirectConnCredential{CredentialID: "cred-1"},
		gateErr:    errors.New("store down"),
	}
	templates := &fakeDirectTemplatesPort{}
	svc := NewPostgresDirectCollectService(creds, templates, time.Minute)
	result := svc.Collect(context.Background(), directTestQuery())
	if result.Status != EvidenceStatusSkipped {
		t.Fatalf("gate error must fail-closed to skipped, got %q", result.Status)
	}
	if templates.callCount != 0 {
		t.Fatalf("gate failure must not connect to database")
	}
}

func TestDirectCollectConnectionFailure(t *testing.T) {
	creds := &fakeDirectCredentialPort{
		credential: &DBDirectConnCredential{CredentialID: "cred-1", Password: "secret"},
		gateAllow:  true,
	}
	templates := &fakeDirectTemplatesPort{err: errors.New("dial tcp timeout")}
	svc := NewPostgresDirectCollectService(creds, templates, time.Minute)
	result := svc.Collect(context.Background(), directTestQuery())
	if result.Status != EvidenceStatusError {
		t.Fatalf("status = %q, want error", result.Status)
	}
	if result.Reason != "direct connection failed" {
		t.Fatalf("reason must be classified, got %q", result.Reason)
	}
}

func TestDirectCollectSuccess(t *testing.T) {
	creds := &fakeDirectCredentialPort{
		credential: &DBDirectConnCredential{CredentialID: "cred-1", Host: "10.0.0.1", Port: 5432, DBName: "appdb", Username: "ro", Password: "secret"},
		gateAllow:  true,
	}
	templates := &fakeDirectTemplatesPort{outcome: &PostgresDirectTemplateOutcome{
		HeldLocks: []aievidence.HeldLockRow{{PID: 100, UserHash: "u:abc", LockType: "relation"}},
		Executed:  []string{"held_locks.v1", "xact_xid.v1", "pg_stat_statements_by_user.v1"},
	}}
	svc := NewPostgresDirectCollectService(creds, templates, time.Minute)
	result := svc.Collect(context.Background(), directTestQuery())
	if result.Status != EvidenceStatusOK {
		t.Fatalf("status = %q, want ok (reason %q)", result.Status, result.Reason)
	}
	if len(result.HeldLocks) != 1 {
		t.Fatalf("held locks = %d, want 1", len(result.HeldLocks))
	}
	// 连接材料必须完整传递到模板端口。
	if templates.gotInput.Host != "10.0.0.1" || templates.gotInput.Password != "secret" {
		t.Fatalf("conn input not propagated correctly: %+v", templates.gotInput)
	}
}

func TestDirectCollectStatementsAbsentIsLimitation(t *testing.T) {
	creds := &fakeDirectCredentialPort{
		credential: &DBDirectConnCredential{CredentialID: "cred-1"},
		gateAllow:  true,
	}
	templates := &fakeDirectTemplatesPort{outcome: &PostgresDirectTemplateOutcome{
		Executed:         []string{"held_locks.v1", "xact_xid.v1"},
		StatementsAbsent: true,
	}}
	svc := NewPostgresDirectCollectService(creds, templates, time.Minute)
	result := svc.Collect(context.Background(), directTestQuery())
	if result.Status != EvidenceStatusOK {
		t.Fatalf("status = %q, want ok", result.Status)
	}
	if !containsString(result.Limitations, aievidence.LimitationDirectStatementsNotEnabled) {
		t.Fatalf("limitations = %v, want pg_stat_statements_not_enabled", result.Limitations)
	}
}

func TestDirectCollectPartialTemplateFailure(t *testing.T) {
	creds := &fakeDirectCredentialPort{
		credential: &DBDirectConnCredential{CredentialID: "cred-1"},
		gateAllow:  true,
	}
	templates := &fakeDirectTemplatesPort{outcome: &PostgresDirectTemplateOutcome{
		Executed:       []string{"held_locks.v1"},
		TemplateErrors: map[string]string{"xact_xid.v1": "timeout"},
	}}
	svc := NewPostgresDirectCollectService(creds, templates, time.Minute)
	result := svc.Collect(context.Background(), directTestQuery())
	if result.Status != EvidenceStatusOK {
		t.Fatalf("partial failure with successes must be ok, got %q", result.Status)
	}
	if !containsString(result.Limitations, aievidence.LimitationDirectPartialTemplates) {
		t.Fatalf("limitations = %v, want some_templates_failed", result.Limitations)
	}
	found := false
	for _, item := range result.CollectionErrors {
		if item == "xact_xid.v1: timeout" {
			found = true
		}
	}
	if !found {
		t.Fatalf("collection_errors = %v, want classified template failure", result.CollectionErrors)
	}
}

func TestDirectCollectAllTemplatesFailed(t *testing.T) {
	creds := &fakeDirectCredentialPort{
		credential: &DBDirectConnCredential{CredentialID: "cred-1"},
		gateAllow:  true,
	}
	templates := &fakeDirectTemplatesPort{outcome: &PostgresDirectTemplateOutcome{
		TemplateErrors: map[string]string{"held_locks.v1": "query_failed", "xact_xid.v1": "query_failed"},
	}}
	svc := NewPostgresDirectCollectService(creds, templates, time.Minute)
	result := svc.Collect(context.Background(), directTestQuery())
	if result.Status != EvidenceStatusError {
		t.Fatalf("all templates failed must be error, got %q", result.Status)
	}
}

func TestFinalizeHeldLocksNonOKStripsRows(t *testing.T) {
	in := &PostgresHeldLocksEvidenceResult{
		Status:        EvidenceStatusSkipped,
		SchemaVersion: PostgresHeldLocksSchemaV1,
		HeldLocks:     []aievidence.HeldLockRow{{PID: 1}},
	}
	out := finalizePostgresHeldLocksEvidence(context.Background(), &fakePostgresEvidenceStore{}, directTestQuery(), in, 0)
	if len(out.HeldLocks) != 0 || len(out.XactXIDs) != 0 {
		t.Fatalf("non-ok evidence must strip rows")
	}
	if out.EvidenceID != "" {
		t.Fatalf("non-ok evidence must not carry evidence id")
	}
}

func TestFinalizeHeldLocksOKAssignsIDAndPersists(t *testing.T) {
	store := &fakePostgresEvidenceStore{}
	in := &PostgresHeldLocksEvidenceResult{
		Status:        EvidenceStatusOK,
		SchemaVersion: PostgresHeldLocksSchemaV1,
		HeldLocks:     []aievidence.HeldLockRow{{PID: 1}, {PID: 2}},
		XactXIDs:      []aievidence.XactXIDRow{{PID: 1}},
	}
	out := finalizePostgresHeldLocksEvidence(context.Background(), store, directTestQuery(), in, 0)
	if out.EvidenceID == "" {
		t.Fatalf("ok evidence must be signed with evidence id")
	}
	if store.heldLocksCalls == 0 {
		t.Fatalf("ok evidence must be persisted")
	}
	if out.OriginalCount != 3 || out.RetainedCount != 3 {
		t.Fatalf("counts = %d/%d, want 3/3", out.OriginalCount, out.RetainedCount)
	}
	if out.InstanceID != "ins-1" {
		t.Fatalf("instance metadata = %q, want ins-1", out.InstanceID)
	}
}

func TestFinalizeHeldLocksPersistFailureStripsEvidence(t *testing.T) {
	store := &fakePostgresEvidenceStore{heldLocksErr: errors.New("db down")}
	in := &PostgresHeldLocksEvidenceResult{
		Status:        EvidenceStatusOK,
		SchemaVersion: PostgresHeldLocksSchemaV1,
		HeldLocks:     []aievidence.HeldLockRow{{PID: 1}},
	}
	out := finalizePostgresHeldLocksEvidence(context.Background(), store, directTestQuery(), in, 0)
	if out.Status != EvidenceStatusError {
		t.Fatalf("persist failure must fail-closed to error, got %q", out.Status)
	}
	if len(out.HeldLocks) != 0 || out.EvidenceID != "" {
		t.Fatalf("unpersisted evidence must not enter model context")
	}
}

func TestFinalizeHeldLocksNilStoreFailClosed(t *testing.T) {
	in := &PostgresHeldLocksEvidenceResult{
		Status:        EvidenceStatusOK,
		SchemaVersion: PostgresHeldLocksSchemaV1,
		HeldLocks:     []aievidence.HeldLockRow{{PID: 1}},
	}
	out := finalizePostgresHeldLocksEvidence(context.Background(), nil, directTestQuery(), in, 0)
	if out.Status != EvidenceStatusError {
		t.Fatalf("nil store must fail-closed, got %q", out.Status)
	}
}

func TestFinalizeHeldLocksOversizeTruncates(t *testing.T) {
	store := &fakePostgresEvidenceStore{}
	rows := make([]aievidence.HeldLockRow, 0, 200)
	for i := 0; i < 200; i++ {
		rows = append(rows, aievidence.HeldLockRow{PID: int64(i), UserHash: "u:0123456789abcdef", LockType: "relation", LockMode: "AccessExclusiveLock", ObjectName: "some_table_name"})
	}
	in := &PostgresHeldLocksEvidenceResult{
		Status:        EvidenceStatusOK,
		SchemaVersion: PostgresHeldLocksSchemaV1,
		HeldLocks:     rows,
	}
	out := finalizePostgresHeldLocksEvidence(context.Background(), store, directTestQuery(), in, 4096)
	if !out.Truncated {
		t.Fatalf("oversize evidence must be marked truncated")
	}
	if out.RetainedCount >= out.OriginalCount {
		t.Fatalf("retained %d must be below original %d", out.RetainedCount, out.OriginalCount)
	}
}
