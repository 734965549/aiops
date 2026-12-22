package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/domain"
	"github.com/734965549/aiops/internal/ai/toolgateway"
)

type fakeScenarioCMDBTopologyPort struct {
	calls  int
	query  CMDBTopologyQuery
	result *CMDBTopologyResult
	err    error
}

func (f *fakeScenarioCMDBTopologyPort) Get(_ context.Context, _ string, q CMDBTopologyQuery) (*CMDBTopologyResult, error) {
	f.calls++
	f.query = q
	if f.err != nil {
		return nil, f.err
	}
	if f.result != nil {
		return f.result, nil
	}
	confidence := 0.7
	return &CMDBTopologyResult{
		Status: EvidenceStatusOK, AnchorResourceID: "res-ecs",
		Nodes: []CMDBTopologyNode{{ResourceID: "res-ecs", Name: "ecs-api", Anchor: true}},
		Edges: []CMDBTopologyEdge{{
			SourceResourceID: "res-ecs", SourceName: "ecs-api",
			TargetResourceID: "res-rds", TargetName: "billing-rds",
			RelationType: "depends_on", Origin: "ai_weave", TrustLevel: "T1",
			EvidenceRefs: []string{"ev-obs-1"}, AIRunID: "weave-run-1",
			Confidence: &confidence, ReasoningSummary: "metric co-occurrence",
		}},
		ExcludedHypothesisEdges: 1,
		Limitations:             []string{"cmdb_topology_hypothesis_excluded"},
	}, nil
}

func TestCollectScenarioCMDBTopologyEvidencePersistsAndExposesProvenance(t *testing.T) {
	alert := elbTestAlert()
	port := &fakeScenarioCMDBTopologyPort{}
	store := &fakePostgresEvidenceStore{}
	out := collectScenarioCMDBTopologyEvidence(context.Background(), "u-1", alert, scenarioCMDBTopologyInputs{
		Port: port, Store: store, MaxBytes: 0,
	})
	if port.calls != 1 || store.cmdbTopologyCalls != 1 {
		t.Fatalf("collector calls mismatch: port=%d store=%d", port.calls, store.cmdbTopologyCalls)
	}
	if out.Topology == nil || out.Topology.Status != EvidenceStatusOK || out.Topology.EvidenceID == "" {
		t.Fatalf("unexpected topology result: %+v", out.Topology)
	}
	if out.Envelope == nil || out.Envelope.Type != EvidenceTypeCMDBTopology || out.Envelope.EvidenceID != out.Topology.EvidenceID {
		t.Fatalf("unexpected envelope: %+v", out.Envelope)
	}
	raw, err := json.Marshal(out.Observation.Data)
	if err != nil {
		t.Fatalf("marshal observation: %v", err)
	}
	for _, field := range []string{
		`"source_resource_id":"res-ecs"`, `"target_resource_id":"res-rds"`,
		`"relation_type":"depends_on"`, `"trust_level":"T1"`,
		`"evidence_refs":["ev-obs-1"]`, `"ai_run_id":"weave-run-1"`,
	} {
		if !strings.Contains(string(raw), field) {
			t.Fatalf("observation missing %s: %s", field, raw)
		}
	}
	if out.Topology.Truncated || len(out.Topology.Nodes) != 1 || len(out.Topology.Edges) != 1 {
		t.Fatalf("unexpected graph: %+v", out.Topology)
	}
}

func TestCollectScenarioCMDBTopologyEvidenceFailsClosedOnPersistError(t *testing.T) {
	port := &fakeScenarioCMDBTopologyPort{}
	store := &fakePostgresEvidenceStore{cmdbTopologyErr: errors.New("db down")}
	out := collectScenarioCMDBTopologyEvidence(context.Background(), "u-1", elbTestAlert(), scenarioCMDBTopologyInputs{
		Port: port, Store: store,
	})
	if out.Topology == nil || out.Topology.Status != EvidenceStatusError || out.Topology.EvidenceID != "" {
		t.Fatalf("persist failure must clear evidence: %+v", out.Topology)
	}
	if out.Topology.Reason != "cmdb_topology_snapshot_persist_failed" {
		t.Fatalf("unexpected reason: %+v", out.Topology)
	}
	if len(out.Topology.Nodes) != 0 || len(out.Topology.Edges) != 0 {
		t.Fatalf("failed evidence must not retain graph: %+v", out.Topology)
	}
}

func TestAnalyzeAlertInjectsCMDBTopologyEvidenceIntoPrompt(t *testing.T) {
	alert := elbTestAlert()
	invoker := &fakeToolInvoker{resp: &toolgateway.ToolResponse{Allowed: true, Data: map[string]any{}}}
	port := &fakeScenarioCMDBTopologyPort{}
	store := &fakePostgresEvidenceStore{}
	svc := NewAnalyzeService(&fakeAnalyzeAlertReader{alert: alert}, invoker, "provider-1", NoopAuditRecorder{})
	svc.SetPostgresEvidence(nil, store, 0)
	svc.SetCMDBTopology(port)
	out, err := svc.AnalyzeAlert(context.Background(), "u-1", AnalyzeAlertInput{AlertID: alert.ID})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if port.calls != 1 || store.cmdbTopologyCalls != 1 {
		t.Fatalf("cmdb topology not collected once: port=%d store=%d", port.calls, store.cmdbTopologyCalls)
	}
	if invoker.captured.Payload[EvidenceTypeCMDBTopology] == nil {
		t.Fatalf("payload missing cmdb_topology: %#v", invoker.captured.Payload)
	}
	if !strings.Contains(invoker.captured.UserPrompt, `"cmdb_topology"`) ||
		!strings.Contains(invoker.captured.UserPrompt, `"ai_run_id":"weave-run-1"`) {
		t.Fatalf("analysis prompt missing cmdb topology evidence: %s", invoker.captured.UserPrompt)
	}
	if out.References == nil || len(out.References) == 0 {
		t.Fatalf("analysis references missing cmdb topology evidence id: %+v", out.References)
	}
	foundRef := false
	for _, ref := range out.References {
		if strings.Contains(ref, store.savedCMDBTopology.EvidenceID) {
			foundRef = true
		}
	}
	if !foundRef {
		t.Fatalf("cmdb topology evidence ref missing: %v", out.References)
	}
}

func TestChatFirstTurnInjectsCMDBTopologyEvidence(t *testing.T) {
	svc, repo, _, _, _, _ := newChatTestServiceForAlert(t, elbTestAlert())
	port := &fakeScenarioCMDBTopologyPort{}
	store := &fakePostgresEvidenceStore{}
	svc.cmdbTopology = port
	svc.cmdbTopologyStore = store
	session := seedChatSession(t, repo, "user-1", domain.SessionContext{Page: "alerts", AlertID: "a1"})
	data := svc.gatherContext(context.Background(), "user-1", &session, "msg-1", chatConversationModeDiagnostic)
	if port.calls != 1 || store.cmdbTopologyCalls != 1 {
		t.Fatalf("chat cmdb topology not collected once: port=%d store=%d", port.calls, store.cmdbTopologyCalls)
	}
	foundEnvelope, foundObs := false, false
	for _, env := range data.EvidenceItems {
		if env.Type == EvidenceTypeCMDBTopology && env.Status == EvidenceStatusOK && env.EvidenceID != "" {
			foundEnvelope = true
		}
	}
	for _, obs := range data.Observations {
		if obs.ToolCode == evidenceToolCMDBTopology && obs.EvidenceID != "" {
			foundObs = true
		}
	}
	if !foundEnvelope || !foundObs {
		t.Fatalf("chat cmdb topology evidence missing: envelope=%v obs=%v items=%+v", foundEnvelope, foundObs, data.EvidenceItems)
	}
}
