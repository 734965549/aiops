package application

import (
	"context"
	"errors"
	"testing"

	aievidence "github.com/734965549/aiops/internal/ai/evidence"
)

func resolutionFixture() *WorkloadResolutionEvidenceResult {
	return &WorkloadResolutionEvidenceResult{
		Status: EvidenceStatusOK, CollectionSource: "cmdb_cluster_network+pod_ip_inventory",
		Resolutions: []WorkloadResolution{
			{PID: 1, Granularity: aievidence.WorkloadGranularityWorkload, WorkloadKind: "Deployment", WorkloadName: "usage", Limitations: []string{"a"}},
			{PID: 2, Granularity: aievidence.WorkloadGranularityNone, GapCode: aievidence.GapClientIPUnclassified},
		},
		Limitations: []string{"l1"},
	}
}

func TestFinalizeWorkloadResolutionPersistsAndLinksToActivity(t *testing.T) {
	store := &fakePostgresEvidenceStore{}
	out := finalizeWorkloadResolutionEvidence(context.Background(), store, PostgresEvidenceQuery{ResourceID: "res-1", InstanceID: "inst-1", From: 10, To: 20}, resolutionFixture(), "ev-activity", 0)
	if out.Status != EvidenceStatusOK || out.EvidenceID == "" || store.workloadCalls != 1 || store.savedWorkload == nil {
		t.Fatalf("snapshot must be persisted: %+v calls=%d", out, store.workloadCalls)
	}
	if out.SourceEvidenceID != "ev-activity" || out.SchemaVersion != WorkloadResolutionEvidenceSchemaV1 || out.ResourceID != "res-1" || out.WindowStart != 10 || out.OriginalCount != 2 || out.RetainedCount != 2 {
		t.Fatalf("metadata: %+v", out)
	}
	if store.savedWorkload.EvidenceID != out.EvidenceID {
		t.Fatalf("the persisted snapshot and the returned evidence must share an id")
	}
}

func TestFinalizeWorkloadResolutionFailsClosed(t *testing.T) {
	store := &fakePostgresEvidenceStore{workloadErr: errors.New("db down")}
	out := finalizeWorkloadResolutionEvidence(context.Background(), store, PostgresEvidenceQuery{}, resolutionFixture(), "ev-activity", 0)
	if out.Status != EvidenceStatusError || out.EvidenceID != "" || len(out.Resolutions) != 0 || out.Reason != "workload_resolution_snapshot_persist_failed" {
		t.Fatalf("an unpersisted snapshot must not carry facts or an anchor: %+v", out)
	}
	if disabled := finalizeWorkloadResolutionEvidence(context.Background(), nil, PostgresEvidenceQuery{}, resolutionFixture(), "x", 0); disabled.Status != EvidenceStatusError || disabled.EvidenceID != "" {
		t.Fatalf("a disabled store must fail closed: %+v", disabled)
	}
	skipped := finalizeWorkloadResolutionEvidence(context.Background(), store, PostgresEvidenceQuery{}, &WorkloadResolutionEvidenceResult{Status: EvidenceStatusSkipped, Reason: "none"}, "x", 0)
	if skipped.Status != EvidenceStatusSkipped || skipped.EvidenceID != "" || store.workloadCalls != 1 {
		t.Fatalf("non-ok evidence is never persisted: %+v calls=%d", skipped, store.workloadCalls)
	}
	if finalizeWorkloadResolutionEvidence(context.Background(), store, PostgresEvidenceQuery{}, nil, "x", 0) != nil {
		t.Fatalf("nil in, nil out")
	}
}

func TestCapWorkloadResolutionBytesDropsTailAndKeepsCounts(t *testing.T) {
	in := resolutionFixture()
	for i := 0; i < 40; i++ {
		in.Resolutions = append(in.Resolutions, WorkloadResolution{PID: int32(100 + i), Granularity: aievidence.WorkloadGranularityNone, GapCode: aievidence.GapClientIPUnclassified})
	}
	in.OriginalCount = len(in.Resolutions)
	capped, err := capWorkloadResolutionBytes(in, 1500)
	if err != nil || !capped.Truncated || len(capped.Resolutions) >= len(in.Resolutions) || capped.RetainedCount != len(capped.Resolutions) {
		t.Fatalf("cap: %+v err=%v", capped, err)
	}
	if capped.Resolutions[0].PID != 1 || capped.OriginalCount != in.OriginalCount {
		t.Fatalf("the most valuable leading entries must survive and original_count is preserved: %+v", capped)
	}
	if _, err := capWorkloadResolutionBytes(in, 20); err == nil {
		t.Fatalf("metadata alone exceeding the budget is an error")
	}
}

func TestWorkloadResolutionAnchorsAndClearing(t *testing.T) {
	postgres := &PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1",
		WorkloadResolutionEvidence: &WorkloadResolutionEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-workload"}}
	found := false
	for _, anchor := range postgresEvidenceAnchors(postgres) {
		found = found || (anchor.ID == "ev-workload" && anchor.ResourceID == "res-1")
	}
	if !found {
		t.Fatalf("workload resolution must be an audit/validation anchor")
	}
	if envelopes := envelopesFromPostgresEvidence(postgres); len(envelopes) != 2 || envelopes[1].Type != "workload_resolution" {
		t.Fatalf("envelope must be an independent evidence type: %+v", envelopes)
	}
	clearPostgresEvidenceRecords(postgres)
	if postgres.WorkloadResolutionEvidence != nil {
		t.Fatalf("clearing session records must also drop dependent snapshots")
	}
}

func TestReusedWorkloadResolutionReattachesToItsActivity(t *testing.T) {
	activity := &PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg"}
	older := &WorkloadResolutionEvidenceResult{EvidenceID: "ev-w1", SourceEvidenceID: "ev-pg", CollectedAt: 10}
	newer := &WorkloadResolutionEvidenceResult{EvidenceID: "ev-w2", SourceEvidenceID: "ev-pg", CollectedAt: 20}
	foreign := &WorkloadResolutionEvidenceResult{EvidenceID: "ev-w3", SourceEvidenceID: "ev-other", CollectedAt: 99}
	attachReusedPostgresEvidence([]EvidenceEnvelope{
		{EvidenceID: "ev-pg", Type: "postgres_activity", Payload: activity},
		{EvidenceID: "ev-w2", Type: "workload_resolution", Payload: newer},
		{EvidenceID: "ev-w1", Type: "workload_resolution", Payload: older},
		{EvidenceID: "ev-w3", Type: "workload_resolution", Payload: foreign},
	})
	if activity.WorkloadResolutionEvidence != newer {
		t.Fatalf("the newest resolution of this activity must win, foreign sources are ignored: %+v", activity.WorkloadResolutionEvidence)
	}
}

func TestCoverageWorkloadResolutionGranularityAndGapPriority(t *testing.T) {
	cases := []struct {
		name       string
		evidence   *WorkloadResolutionEvidenceResult
		wantStatus string
		wantGap    string
	}{
		{"not collected", nil, EvidenceCoverageMissing, aievidence.GapWorkloadResolutionUnavail},
		{"skipped", &WorkloadResolutionEvidenceResult{Status: EvidenceStatusSkipped, Reason: "no addresses"}, EvidenceCoverageMissing, aievidence.GapWorkloadResolutionUnavail},
		{"failed timeout", &WorkloadResolutionEvidenceResult{Status: EvidenceStatusError, Reason: "resolve timeout"}, EvidenceCoverageFailed, aievidence.GapCollectorTimeout},
		{"not persisted", &WorkloadResolutionEvidenceResult{Status: EvidenceStatusOK}, EvidenceCoverageMissing, aievidence.GapWorkloadResolutionUnavail},
		{"workload", &WorkloadResolutionEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-w", Resolutions: []WorkloadResolution{{PID: 1, Granularity: aievidence.WorkloadGranularityWorkload}}}, EvidenceCoverageOK, ""},
		{"node only overlay", &WorkloadResolutionEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-w", Resolutions: []WorkloadResolution{{PID: 1, Granularity: aievidence.WorkloadGranularityNode, GapCode: aievidence.GapOverlaySNATNodeOnly}}}, EvidenceCoveragePartial, aievidence.GapOverlaySNATNodeOnly},
		{"node only plain", &WorkloadResolutionEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-w", Resolutions: []WorkloadResolution{{PID: 1, Granularity: aievidence.WorkloadGranularityNode}}}, EvidenceCoveragePartial, aievidence.GapWorkloadResolutionUnavail},
		{"ecs resource only", &WorkloadResolutionEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-w", Resolutions: []WorkloadResolution{{PID: 1, Granularity: aievidence.WorkloadGranularityResource}}}, EvidenceCoveragePartial, aievidence.GapWorkloadResolutionUnavail},
		{"ambiguous beats inventory gap", &WorkloadResolutionEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-w", Resolutions: []WorkloadResolution{{PID: 1, GapCode: aievidence.GapPodInventoryGap}, {PID: 2, Ambiguous: true, GapCode: aievidence.GapPodIPAmbiguous}}}, EvidenceCoverageMissing, aievidence.GapPodIPAmbiguous},
		{"rbac beats inventory", &WorkloadResolutionEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-w", Resolutions: []WorkloadResolution{{PID: 1, GapCode: aievidence.GapPodInventoryGap}}, Limitations: []string{aievidence.GapCCERBACDenied}}, EvidenceCoverageMissing, aievidence.GapCCERBACDenied},
		{"unclassified", &WorkloadResolutionEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-w", Resolutions: []WorkloadResolution{{PID: 1, GapCode: aievidence.GapClientIPUnclassified}}}, EvidenceCoverageMissing, aievidence.GapClientIPUnclassified},
		{"nothing specific", &WorkloadResolutionEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-w", Resolutions: []WorkloadResolution{{PID: 1}}}, EvidenceCoverageMissing, aievidence.GapWorkloadResolutionUnavail},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, _, _, gap := clientWorkloadResolutionCoverage(&PostgresEvidenceResult{WorkloadResolutionEvidence: tc.evidence})
			if status != tc.wantStatus || gap != tc.wantGap {
				t.Fatalf("status=%s gap=%s, want %s/%s", status, gap, tc.wantStatus, tc.wantGap)
			}
			if gap != "" && !aievidence.IsKnownGapCode(gap) {
				t.Fatalf("gap %q must be a registered code", gap)
			}
		})
	}
}

func TestApplicationCauseGroupNeedsWorkloadLevelIdentity(t *testing.T) {
	postgres := &PostgresEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-pg", ResourceID: "res-1",
		WorkloadResolutionEvidence: &WorkloadResolutionEvidenceResult{Status: EvidenceStatusOK, EvidenceID: "ev-w",
			Resolutions: []WorkloadResolution{{PID: 1, Granularity: aievidence.WorkloadGranularityWorkload}}}}
	coverage := evaluatePostgresLongTransactionProfile(gapTestData(postgres))
	if item := gapItems(coverage)["client_workload_resolution"]; item.Status != EvidenceCoverageOK || item.EvidenceID != "ev-w" || item.GapCode != "" {
		t.Fatalf("workload-level identity is ok and cites the snapshot: %+v", item)
	}
	postgres.WorkloadResolutionEvidence.Resolutions[0].Granularity = aievidence.WorkloadGranularityNode
	coverage = evaluatePostgresLongTransactionProfile(gapTestData(postgres))
	if coverage.ApplicationCause == nil || coverage.ApplicationCause.Satisfied {
		t.Fatalf("node-level identity must not satisfy the application cause group: %+v", coverage.ApplicationCause)
	}
}
