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
