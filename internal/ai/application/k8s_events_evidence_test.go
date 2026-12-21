package application

import (
	"testing"
)

func TestReusedK8sWorkloadEventsReattachesToItsActivity(t *testing.T) {
	activity := &PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg"}
	older := &K8sWorkloadEventsResult{EvidenceID: "ev-k1", SourceEvidenceID: "ev-pg", CollectedAt: 10}
	newer := &K8sWorkloadEventsResult{EvidenceID: "ev-k2", SourceEvidenceID: "ev-pg", CollectedAt: 20}
	foreign := &K8sWorkloadEventsResult{EvidenceID: "ev-k3", SourceEvidenceID: "ev-other", CollectedAt: 99}
	attachReusedPostgresEvidence([]EvidenceEnvelope{
		{EvidenceID: "ev-pg", Type: "postgres_activity", Payload: activity},
		{EvidenceID: "ev-k2", Type: "k8s_workload_events", Payload: newer},
		{EvidenceID: "ev-k1", Type: "k8s_workload_events", Payload: older},
		{EvidenceID: "ev-k3", Type: "k8s_workload_events", Payload: foreign},
	})
	if activity.K8sWorkloadEventsEvidence != newer {
		t.Fatalf("the newest k8s events evidence of this activity must win, foreign sources are ignored: %+v", activity.K8sWorkloadEventsEvidence)
	}
}

func TestK8sWorkloadEventsAnchorsAndClearing(t *testing.T) {
	postgres := &PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1",
		K8sWorkloadEventsEvidence: &K8sWorkloadEventsResult{Status: EvidenceStatusOK, EvidenceID: "ev-k8s"}}
	found := false
	for _, anchor := range postgresEvidenceAnchors(postgres) {
		found = found || (anchor.ID == "ev-k8s" && anchor.ResourceID == "res-1")
	}
	if !found {
		t.Fatalf("k8s workload events must be an audit/validation anchor")
	}
	envelopes := envelopesFromPostgresEvidence(postgres)
	if len(envelopes) != 2 || envelopes[1].Type != "k8s_workload_events" {
		t.Fatalf("envelope must be an independent evidence type: %+v", envelopes)
	}
	clearPostgresEvidenceRecords(postgres)
	if postgres.K8sWorkloadEventsEvidence != nil {
		t.Fatalf("clearing session records must also drop dependent snapshots")
	}
}
