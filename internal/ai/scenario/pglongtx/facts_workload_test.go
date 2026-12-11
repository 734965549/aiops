package pglongtx

import (
	"strings"
	"testing"

	"github.com/734965549/aiops/internal/ai/engine"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func workloadActivity() *evidence.PostgresEvidenceResult {
	activity := activityFixture()
	activity.WorkloadResolutionEvidence = &evidence.WorkloadResolutionEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-workload-1",
		Resolutions: []evidence.WorkloadResolution{
			{PID: 11, Granularity: evidence.WorkloadGranularityWorkload, Namespace: "billing", WorkloadKind: "Deployment", WorkloadName: "usage", ClusterName: "prod-cce", PodName: "usage-7d9f-abcde", NodeName: "node-1"},
			{PID: 12, Granularity: evidence.WorkloadGranularityNode, ClusterName: "prod-cce", GapCode: evidence.GapOverlaySNATNodeOnly},
			{PID: 13, Granularity: evidence.WorkloadGranularityResource},
			{PID: 14, Ambiguous: true},
		},
	}
	return activity
}

func TestDeriveFactsWorkloadResolution(t *testing.T) {
	facts := New().DeriveFacts([]engine.Evidence{{EvidenceID: "ev-pg-1", Type: "postgres_activity", Status: "ok", Payload: workloadActivity()}})
	var got []engine.Fact
	for _, fact := range facts {
		if fact.Kind == "postgres_client_workload" {
			got = append(got, fact)
		}
	}
	if len(got) != maxWorkloadFacts {
		t.Fatalf("workload facts must be capped at %d: %+v", maxWorkloadFacts, got)
	}
	if got[0].Pointer != "/resolutions/0" || got[0].EvidenceIDs[0] != "ev-workload-1" {
		t.Fatalf("anchor must point at the resolution entry: %+v", got[0])
	}
	for _, want := range []string{"会话 11", "billing/Deployment/usage", "集群 prod-cce", "Pod usage-7d9f-abcde", "不依赖客户端自报的 application_name", "不确认应用侧原因"} {
		if !strings.Contains(got[0].Statement, want) {
			t.Errorf("workload-level statement missing %q: %s", want, got[0].Statement)
		}
	}
	if !strings.Contains(got[1].Statement, "仅节点级") || !strings.Contains(got[1].Statement, "无法确认具体工作负载") {
		t.Fatalf("overlay node statement must refuse a workload claim: %s", got[1].Statement)
	}
	if !strings.Contains(got[2].Statement, "非容器 ECS 资源") {
		t.Fatalf("resource-level statement: %s", got[2].Statement)
	}
}

func TestWorkloadStatementNeverClaimsAmbiguousOrUnresolved(t *testing.T) {
	ambiguous := workloadStatement(evidence.WorkloadResolution{PID: 9, Ambiguous: true, WorkloadName: "must-not-appear"})
	if !strings.Contains(ambiguous, "无法唯一归属") || strings.Contains(ambiguous, "must-not-appear") {
		t.Fatalf("ambiguous: %s", ambiguous)
	}
	unresolved := workloadStatement(evidence.WorkloadResolution{PID: 9, GapCode: evidence.GapPodInventoryGap})
	if !strings.Contains(unresolved, "无法解析") || !strings.Contains(unresolved, evidence.GapPodInventoryGap) {
		t.Fatalf("unresolved: %s", unresolved)
	}
}

func TestDeriveFactsWorkloadSkippedWithoutOKEvidence(t *testing.T) {
	activity := workloadActivity()
	activity.WorkloadResolutionEvidence.Status = evidence.EvidenceStatusError
	for _, fact := range New().DeriveFacts([]engine.Evidence{{EvidenceID: "ev-pg-1", Type: "postgres_activity", Status: "ok", Payload: activity}}) {
		if fact.Kind == "postgres_client_workload" {
			t.Fatalf("failed resolution must not yield workload facts: %+v", fact)
		}
	}
	activity.WorkloadResolutionEvidence = nil
	if got := workloadFacts(nil); got != nil {
		t.Fatalf("nil evidence: %+v", got)
	}
}
