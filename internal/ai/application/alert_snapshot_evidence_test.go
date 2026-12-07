package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
)

type fakeAlertSnapshotStore struct {
	saved []*AlertSnapshotEvidenceResult
	err   error
}

func (f *fakeAlertSnapshotStore) SaveAlertSnapshot(_ context.Context, ev *AlertSnapshotEvidenceResult) error {
	if f.err != nil {
		return f.err
	}
	f.saved = append(f.saved, ev)
	return nil
}

func w1fTestAlert() *AlertContext {
	return &AlertContext{
		ID: "al-1", Name: "HighCPU", Severity: "critical", Status: "firing",
		ApplicationID: "app-1", ResourceID: "res-1", FirstSeenAt: 1700000000,
	}
}

func TestEvidenceAlertSnapshotPersistsAndInjectsID(t *testing.T) {
	store := &fakeAlertSnapshotStore{}
	ev := evidenceAlertSnapshot(context.Background(), store, w1fTestAlert(), 0)
	if ev == nil {
		t.Fatal("evidencing must succeed")
	}
	if len(store.saved) != 1 {
		t.Fatalf("expected one save, got %d", len(store.saved))
	}
	if !strings.HasPrefix(ev.EvidenceID, "ev-") {
		t.Fatalf("evidence id malformed: %q", ev.EvidenceID)
	}
	if ev.SchemaVersion != AlertSnapshotEvidenceSchemaV1 {
		t.Fatalf("schema mismatch: %q", ev.SchemaVersion)
	}
	// 模型可 cite 前提：evidence_id 在快照内且与外层一致。
	if ev.Alert["evidence_id"] != ev.EvidenceID {
		t.Fatalf("snapshot must carry evidence_id: %v", ev.Alert["evidence_id"])
	}
	if ev.AlertID != "al-1" || ev.ResourceID != "res-1" {
		t.Fatalf("identity fields wrong: %+v", ev)
	}
}

func TestEvidenceAlertSnapshotPersistFailureDegradesToNil(t *testing.T) {
	store := &fakeAlertSnapshotStore{err: errors.New("db down")}
	ev := evidenceAlertSnapshot(context.Background(), store, w1fTestAlert(), 0)
	if ev != nil {
		t.Fatal("persist failure must degrade to nil (best-effort, pre-W1f semantics)")
	}
}

func TestEvidenceAlertSnapshotNilStoreNoop(t *testing.T) {
	if ev := evidenceAlertSnapshot(context.Background(), nil, w1fTestAlert(), 0); ev != nil {
		t.Fatal("nil store must be noop")
	}
}

func TestCapAlertSnapshotBytesTrimsAnnotations(t *testing.T) {
	alert := w1fTestAlert()
	alert.Annotations = map[string]any{"big": strings.Repeat("x", 4096)}
	ev := &AlertSnapshotEvidenceResult{
		SchemaVersion: AlertSnapshotEvidenceSchemaV1, EvidenceID: "ev-1", AlertID: alert.ID,
		Status: EvidenceStatusOK, Alert: alertSnapshot(alert),
	}
	capped := capAlertSnapshotBytes(ev, 1024)
	if !capped.Truncated {
		t.Fatal("oversized snapshot must be marked truncated")
	}
	if _, ok := capped.Alert["annotations"]; ok {
		t.Fatal("annotations must be trimmed first")
	}
	// 核心字段必须保留。
	if capped.Alert["name"] != "HighCPU" {
		t.Fatal("core fields must survive trimming")
	}
}

func TestEnvelopesFromAlertSnapshotShape(t *testing.T) {
	store := &fakeAlertSnapshotStore{}
	ev := evidenceAlertSnapshot(context.Background(), store, w1fTestAlert(), 0)
	envs := envelopesFromAlertSnapshot(ev)
	if len(envs) != 1 {
		t.Fatalf("expected one envelope, got %d", len(envs))
	}
	env := envs[0]
	if env.Type != "alert_snapshot" || env.EvidenceID != ev.EvidenceID || env.Status != EvidenceStatusOK {
		t.Fatalf("envelope malformed: %+v", env)
	}
	// subject 必须是资源业务 ID（asset_resource 上下文关联口径），不是告警 ID。
	if env.Subject != "res-1" {
		t.Fatalf("subject must be resource id, got %q", env.Subject)
	}
	if envelopesFromAlertSnapshot(nil) != nil {
		t.Fatal("nil evidence must produce nil envelopes")
	}
}

func TestAlertSnapshotForModelFallbackParity(t *testing.T) {
	alert := w1fTestAlert()
	// 未证据化：与实时读取逐字节一致（pre-W1f 语义）。
	data := &chatContextData{Alert: alert}
	got := alertSnapshotForModel(data)
	if _, ok := got["evidence_id"]; ok {
		t.Fatal("unevidenced snapshot must not fabricate evidence_id")
	}
	if got["name"] != "HighCPU" {
		t.Fatalf("fallback mismatch: %+v", got)
	}
	// 已证据化：模型所见即落库 payload。
	store := &fakeAlertSnapshotStore{}
	ev := evidenceAlertSnapshot(context.Background(), store, alert, 0)
	data.AlertSnapshot = ev
	got2 := alertSnapshotForModel(data)
	if got2["evidence_id"] != ev.EvidenceID {
		t.Fatal("evidenced snapshot must expose evidence_id to model")
	}
}

// 校验链集成：信封进入 EvidenceItems 后 answer validator 视 ev 引用为合法。
func TestAlertSnapshotEnvelopeWhitelistsCitation(t *testing.T) {
	store := &fakeAlertSnapshotStore{}
	ev := evidenceAlertSnapshot(context.Background(), store, w1fTestAlert(), 0)
	data := &chatContextData{Alert: w1fTestAlert(), AlertSnapshot: ev}
	for _, env := range envelopesFromAlertSnapshot(ev) {
		appendEvidenceEnvelope(data, env)
	}
	found := false
	for _, env := range data.EvidenceItems {
		if env.EvidenceID == ev.EvidenceID && env.Status == EvidenceStatusOK {
			found = true
		}
	}
	if !found {
		t.Fatal("alert snapshot envelope must be registered for validation whitelist")
	}
	_ = domain.Reference{} // 防止误删 import（占位）
}
