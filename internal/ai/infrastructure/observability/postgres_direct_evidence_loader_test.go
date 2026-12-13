package observability

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
)

// postgres_direct_evidence_loader_test.go 直连证据回流适配器单测：
// 实例坐标查询、数据范围拒绝 fail-closed 降级、payload 解码、凭据状态探测。

type fakeLatestEvidenceFinder struct {
	evidenceID string
	err        error
	gotType    string
	gotInst    string
}

func (f *fakeLatestEvidenceFinder) FindLatestIDByTypeAndInstance(ctx context.Context, evidenceType, cloudResourceID string) (string, error) {
	f.gotType = evidenceType
	f.gotInst = cloudResourceID
	return f.evidenceID, f.err
}

type fakeAuthorizedLoader struct {
	detail *obsapp.EvidenceDetail
	err    error
}

func (f *fakeAuthorizedLoader) LoadEvidenceForInternalReuse(ctx context.Context, actor obsapp.Actor, evidenceID string) (*obsapp.EvidenceDetail, error) {
	return f.detail, f.err
}

type fakeDirectCredentialProbe struct {
	has bool
}

func (f *fakeDirectCredentialProbe) ResolveForInstance(ctx context.Context, accountID, instanceID string) (*aiapp.DBDirectConnCredential, error) {
	return nil, nil
}

func (f *fakeDirectCredentialProbe) HasCredential(ctx context.Context, accountID, instanceID string) bool {
	return f.has
}

func (f *fakeDirectCredentialProbe) TryMarkCollected(ctx context.Context, credentialID string, cutoff, now time.Time) (bool, error) {
	return true, nil
}

func TestDirectLoaderReturnsEvidenceWhenPresent(t *testing.T) {
	finder := &fakeLatestEvidenceFinder{evidenceID: "ev-test-1"}
	payload, _ := json.Marshal(&aiapp.PostgresHeldLocksEvidenceResult{
		Status: "ok", SchemaVersion: aiapp.PostgresHeldLocksSchemaV1, EvidenceID: "ev-test-1", InstanceID: "ins-1",
	})
	loader := &fakeAuthorizedLoader{detail: &obsapp.EvidenceDetail{EvidenceID: "ev-test-1", Payload: payload}}
	creds := &fakeDirectCredentialProbe{has: true}
	sut := NewPostgresDirectEvidenceLoader(finder, loader, creds)
	view, err := sut.LoadLatest(context.Background(), "user-1", "acc-1", "ins-1")
	if err != nil {
		t.Fatalf("load error: %v", err)
	}
	if view.Evidence == nil || view.Evidence.EvidenceID != "ev-test-1" {
		t.Fatalf("evidence must be decoded, got %+v", view.Evidence)
	}
	if !view.CredentialRegistered {
		t.Fatalf("credential status must be probed")
	}
	if finder.gotType != "postgres_held_locks" || finder.gotInst != "ins-1" {
		t.Fatalf("finder coords = %q/%q", finder.gotType, finder.gotInst)
	}
}

func TestDirectLoaderEmptyWhenNoSnapshot(t *testing.T) {
	sut := NewPostgresDirectEvidenceLoader(&fakeLatestEvidenceFinder{evidenceID: ""}, &fakeAuthorizedLoader{}, &fakeDirectCredentialProbe{has: true})
	view, err := sut.LoadLatest(context.Background(), "user-1", "acc-1", "ins-1")
	if err != nil {
		t.Fatalf("load error: %v", err)
	}
	if view.Evidence != nil {
		t.Fatalf("no snapshot must yield nil evidence")
	}
	if !view.CredentialRegistered {
		t.Fatalf("credential status must still be probed for gap classification")
	}
}

func TestDirectLoaderScopeDeniedDegradesToEmpty(t *testing.T) {
	finder := &fakeLatestEvidenceFinder{evidenceID: "ev-test-1"}
	loader := &fakeAuthorizedLoader{err: errors.New("scope denied")}
	sut := NewPostgresDirectEvidenceLoader(finder, loader, &fakeDirectCredentialProbe{})
	view, err := sut.LoadLatest(context.Background(), "user-1", "acc-1", "ins-1")
	// 数据范围拒绝 fail-closed 降级为空视图，错误不出响应。
	if err != nil {
		t.Fatalf("scope denial must degrade not error, got %v", err)
	}
	if view.Evidence != nil {
		t.Fatalf("scope-denied evidence must not enter view")
	}
}

func TestDirectLoaderCorruptPayloadDegrades(t *testing.T) {
	finder := &fakeLatestEvidenceFinder{evidenceID: "ev-test-1"}
	loader := &fakeAuthorizedLoader{detail: &obsapp.EvidenceDetail{EvidenceID: "ev-test-1", Payload: json.RawMessage("{corrupt")}}
	sut := NewPostgresDirectEvidenceLoader(finder, loader, &fakeDirectCredentialProbe{})
	view, err := sut.LoadLatest(context.Background(), "user-1", "acc-1", "ins-1")
	if err != nil {
		t.Fatalf("corrupt payload must degrade not error")
	}
	if view.Evidence != nil {
		t.Fatalf("corrupt payload must not enter view")
	}
}

func TestDirectLoaderEmptyInstanceShortCircuits(t *testing.T) {
	finder := &fakeLatestEvidenceFinder{evidenceID: "ev-test-1"}
	sut := NewPostgresDirectEvidenceLoader(finder, &fakeAuthorizedLoader{}, &fakeDirectCredentialProbe{})
	view, err := sut.LoadLatest(context.Background(), "user-1", "acc-1", "")
	if err != nil {
		t.Fatalf("empty instance must not error")
	}
	if view.Evidence != nil {
		t.Fatalf("empty instance must yield nil evidence")
	}
	if finder.gotInst != "" {
		t.Fatalf("finder must not be invoked for empty instance")
	}
}

func TestDirectLoaderNilDependenciesSafe(t *testing.T) {
	sut := NewPostgresDirectEvidenceLoader(nil, nil, nil)
	view, err := sut.LoadLatest(context.Background(), "user-1", "acc-1", "ins-1")
	if err != nil || view == nil {
		t.Fatalf("nil deps must yield empty view")
	}
}
