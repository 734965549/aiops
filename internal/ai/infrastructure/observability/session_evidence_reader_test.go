package observability

import (
	"context"
	"encoding/json"
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	obsapp "github.com/734965549/aiops/internal/observability/application"
	obsdomain "github.com/734965549/aiops/internal/observability/domain"
	apperr "github.com/734965549/aiops/pkg/errors"
)

type fakeEvidenceLinkLister struct {
	links []*obsdomain.EvidenceLink
}

func (f *fakeEvidenceLinkLister) ListBySubject(_ context.Context, _, _ string) ([]*obsdomain.EvidenceLink, error) {
	return f.links, nil
}

type fakeAuthorizedEvidenceLoader struct {
	details map[string]*obsapp.EvidenceDetail
	errs    map[string]error
}

func (f *fakeAuthorizedEvidenceLoader) LoadEvidenceForInternalReuse(_ context.Context, _ obsapp.Actor, evidenceID string) (*obsapp.EvidenceDetail, error) {
	if err := f.errs[evidenceID]; err != nil {
		return nil, err
	}
	return f.details[evidenceID], nil
}

func metricDetail(t *testing.T, evidenceID string) *obsapp.EvidenceDetail {
	t.Helper()
	payload, err := json.Marshal(&aiapp.MetricEvidenceResult{
		Status: aiapp.EvidenceStatusOK, EvidenceID: evidenceID, SchemaVersion: "ai.metric_evidence.v1",
		ResourceID: "res-1", CollectedAt: 100, Metrics: []aiapp.MetricEvidence{{Metric: "cpu_util", EvidenceID: evidenceID + "-series"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &obsapp.EvidenceDetail{
		EvidenceID: evidenceID, EvidenceType: "metrics", ResourceID: "res-1",
		CollectedAt: 100, Status: "ok", Payload: payload,
	}
}

func TestSessionEvidenceReaderDecodeDeduplicateAndSkipDenied(t *testing.T) {
	detail := metricDetail(t, "ev-1")
	reader := NewSessionEvidenceReader(
		&fakeEvidenceLinkLister{links: []*obsdomain.EvidenceLink{
			{EvidenceID: "ev-1"}, {EvidenceID: "ev-1"}, {EvidenceID: "ev-denied"}, {EvidenceID: "ev-missing"},
		}},
		&fakeAuthorizedEvidenceLoader{
			details: map[string]*obsapp.EvidenceDetail{"ev-1": detail, "ev-missing": nil},
			errs:    map[string]error{"ev-denied": apperr.New(apperr.CodePermissionDenied, "denied")},
		},
	)
	result, err := reader.ListBySession(context.Background(), "u-1", "s-1", 10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(result.Envelopes) != 2 {
		t.Fatalf("envelopes = %+v", result.Envelopes)
	}
	env := result.Envelopes[0]
	if env.EvidenceID != "ev-1" || env.Type != "metrics" || env.CollectedAt != 100 {
		t.Fatalf("unexpected envelope: %+v", env)
	}
	payload, ok := env.Payload.(*aiapp.MetricEvidenceResult)
	if !ok || payload.EvidenceID != "ev-1" {
		t.Fatalf("payload not decoded as metric evidence: %#v", env.Payload)
	}
	if result.Envelopes[1].EvidenceID != "ev-1-series" || result.Envelopes[1].Payload != env.Payload {
		t.Fatalf("series evidence id not expanded with shared payload: %+v", result.Envelopes[1])
	}
	if result.Skipped != 2 {
		t.Fatalf("skipped = %d, want denied + missing", result.Skipped)
	}
}

func TestDecodeEvidencePayloadSupportsPostgresDimensionSnapshots(t *testing.T) {
	topPayload, err := json.Marshal(&aiapp.PostgresTopSQLEvidenceResult{Status: "ok", EvidenceID: "ev-top", SourceEvidenceID: "ev-activity"})
	if err != nil {
		t.Fatal(err)
	}
	waitPayload, err := json.Marshal(&aiapp.PostgresWaitEventEvidenceResult{Status: "ok", EvidenceID: "ev-wait", SourceEvidenceID: "ev-activity"})
	if err != nil {
		t.Fatal(err)
	}
	top, ok := decodeEvidencePayload(&obsapp.EvidenceDetail{EvidenceType: "postgres_top_sql", Payload: topPayload})
	if !ok {
		t.Fatal("postgres_top_sql payload must decode for session reuse")
	}
	if decoded, ok := top.(*aiapp.PostgresTopSQLEvidenceResult); !ok || decoded.SourceEvidenceID != "ev-activity" {
		t.Fatalf("unexpected top sql payload: %#v", top)
	}
	wait, ok := decodeEvidencePayload(&obsapp.EvidenceDetail{EvidenceType: "postgres_wait_events", Payload: waitPayload})
	if !ok {
		t.Fatal("postgres_wait_events payload must decode for session reuse")
	}
	if decoded, ok := wait.(*aiapp.PostgresWaitEventEvidenceResult); !ok || decoded.SourceEvidenceID != "ev-activity" {
		t.Fatalf("unexpected wait events payload: %#v", wait)
	}
	tracePayload, err := json.Marshal(&aiapp.TraceEvidenceResult{Status: "ok", EvidenceID: "ev-tr", SourceEvidenceID: "ev-activity"})
	if err != nil {
		t.Fatal(err)
	}
	trace, ok := decodeEvidencePayload(&obsapp.EvidenceDetail{EvidenceType: "trace", Payload: tracePayload})
	if !ok {
		t.Fatal("trace payload must decode for session reuse")
	}
	if decoded, ok := trace.(*aiapp.TraceEvidenceResult); !ok || decoded.SourceEvidenceID != "ev-activity" {
		t.Fatalf("unexpected trace payload: %#v", trace)
	}
	k8sPayload, err := json.Marshal(&aiapp.K8sWorkloadEventsResult{Status: "ok", EvidenceID: "ev-k8s", SourceEvidenceID: "ev-activity"})
	if err != nil {
		t.Fatal(err)
	}
	k8sEvents, ok := decodeEvidencePayload(&obsapp.EvidenceDetail{EvidenceType: "k8s_workload_events", Payload: k8sPayload})
	if !ok {
		t.Fatal("k8s_workload_events payload must decode for session reuse")
	}
	if decoded, ok := k8sEvents.(*aiapp.K8sWorkloadEventsResult); !ok || decoded.SourceEvidenceID != "ev-activity" {
		t.Fatalf("unexpected k8s workload events payload: %#v", k8sEvents)
	}
}

func TestSessionEvidenceReaderPrioritizesNewestLinksWithinLimit(t *testing.T) {
	detail := func(evidenceID string) *obsapp.EvidenceDetail {
		payload, err := json.Marshal(&aiapp.PostgresEvidenceResult{
			Status: aiapp.EvidenceStatusOK, EvidenceID: evidenceID, SchemaVersion: aiapp.PostgresEvidenceSchemaV2, CollectedAt: 100,
		})
		if err != nil {
			t.Fatal(err)
		}
		return &obsapp.EvidenceDetail{EvidenceID: evidenceID, EvidenceType: "postgres_activity", Status: "ok", Payload: payload, CollectedAt: 100}
	}
	reader := NewSessionEvidenceReader(
		&fakeEvidenceLinkLister{links: []*obsdomain.EvidenceLink{{EvidenceID: "ev-old"}, {EvidenceID: "ev-mid"}, {EvidenceID: "ev-new"}}},
		&fakeAuthorizedEvidenceLoader{details: map[string]*obsapp.EvidenceDetail{
			"ev-old": detail("ev-old"), "ev-mid": detail("ev-mid"), "ev-new": detail("ev-new"),
		}},
	)
	result, err := reader.ListBySession(context.Background(), "u-1", "s-1", 2)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(result.Envelopes) != 2 || result.Envelopes[0].EvidenceID != "ev-new" || result.Envelopes[1].EvidenceID != "ev-mid" {
		t.Fatalf("reuse must prioritize newest links: %+v", result.Envelopes)
	}
	if result.Skipped != 1 {
		t.Fatalf("oldest link must be counted as skipped once the read window is full: %+v", result)
	}
}

func TestSessionEvidenceReaderSkipsUnknownTypeAndPurgedPayload(t *testing.T) {
	reader := NewSessionEvidenceReader(
		&fakeEvidenceLinkLister{links: []*obsdomain.EvidenceLink{{EvidenceID: "ev-unknown"}, {EvidenceID: "ev-purged"}}},
		&fakeAuthorizedEvidenceLoader{details: map[string]*obsapp.EvidenceDetail{
			"ev-unknown": {EvidenceID: "ev-unknown", EvidenceType: "unknown", Status: "ok", Payload: json.RawMessage(`{}`)},
			"ev-purged":  {EvidenceID: "ev-purged", EvidenceType: "metrics", Status: "ok"},
		}},
	)
	result, err := reader.ListBySession(context.Background(), "u-1", "s-1", 10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(result.Envelopes) != 0 || result.Skipped != 2 {
		t.Fatalf("result = %+v", result)
	}
}
