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

func TestWorkloadStatementServiceBindingComparison(t *testing.T) {
	base := evidence.WorkloadResolution{
		PID: 11, Granularity: evidence.WorkloadGranularityWorkload, Namespace: "billing",
		WorkloadKind: "Deployment", WorkloadName: "usage", ClusterName: "prod-cce",
	}
	cases := []struct {
		name   string
		mutate func(*evidence.WorkloadResolution)
		want   []string
		absent []string
	}{
		{
			name: "consistent stays T2 and never upgrades identity",
			mutate: func(item *evidence.WorkloadResolution) {
				item.SelfReportedName = "jgcloud-usage"
				item.BoundServices = []string{"jgcloud-usage"}
				item.ServiceBindingComparison = evidence.ServiceBindingConsistent
			},
			want: []string{"jgcloud-usage", "一致", "T2 名称互证，不升级身份结论"},
		},
		{
			name: "inconsistent is a finding",
			mutate: func(item *evidence.WorkloadResolution) {
				item.SelfReportedName = "jgcloud-usage"
				item.BoundServices = []string{"other-service"}
				item.ServiceBindingComparison = evidence.ServiceBindingInconsistent
			},
			want: []string{"不一致", "other-service", "需要处置的发现"},
		},
		{
			name: "unverified stays a T1 clue without implying the app is fine",
			mutate: func(item *evidence.WorkloadResolution) {
				item.SelfReportedName = "jgcloud-usage"
				item.ServiceBindingComparison = evidence.ServiceBindingUnverified
			},
			want: []string{"无法互证", "T1 线索"},
		},
		{
			name: "no self-report lists observed service names",
			mutate: func(item *evidence.WorkloadResolution) {
				item.BoundServices = []string{"usage-api"}
				item.ServiceBindingComparison = evidence.ServiceBindingNoSelfReport
			},
			want:   []string{"未自报 application_name", "usage-api"},
			absent: []string{"不一致"},
		},
		{
			name:   "no comparison leaves the statement unchanged",
			mutate: func(item *evidence.WorkloadResolution) {},
			absent: []string{"互证", "不一致", "未自报"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := base
			tc.mutate(&item)
			statement := workloadStatement(item)
			for _, want := range tc.want {
				if !strings.Contains(statement, want) {
					t.Errorf("missing %q: %s", want, statement)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(statement, absent) {
					t.Errorf("must not contain %q: %s", absent, statement)
				}
			}
		})
	}
}

func TestAppLogFactDisclosesWorkloadAnchoredRetrieval(t *testing.T) {
	appLog := &evidence.ApplicationLogEvidenceResult{
		Status: evidence.EvidenceStatusOK, EvidenceID: "ev-app-1",
		Entries: []evidence.ApplicationLogEntry{
			{Timestamp: "2026-12-09T15:46:00Z", Severity: "ERROR", Service: "usage-collector", BodySummary: "tx aborted", MatchedWorkload: "billing/Deployment/usage-collector"},
			{Timestamp: "2026-12-09T15:47:00Z", Severity: "WARN", Service: "jgcloud-usage", BodySummary: "slow"},
		},
	}
	facts := appLogFacts(appLog)
	if len(facts) != 2 {
		t.Fatalf("facts: %+v", facts)
	}
	if !strings.Contains(facts[0].Statement, "billing/Deployment/usage-collector") || !strings.Contains(facts[0].Statement, "不依赖自报名称") {
		t.Fatalf("workload-anchored entry must disclose the retrieval path: %s", facts[0].Statement)
	}
	if strings.Contains(facts[1].Statement, "锚定检索") {
		t.Fatalf("candidate-path entry must not claim workload anchoring: %s", facts[1].Statement)
	}
}
