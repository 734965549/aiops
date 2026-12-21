package observability

import (
	"testing"

	aiapp "github.com/734965549/aiops/internal/ai/application"
	"github.com/734965549/aiops/internal/ai/evidence"
)

func k8sResolutionWith(items ...aiapp.WorkloadResolution) *aiapp.WorkloadResolutionEvidenceResult {
	return &aiapp.WorkloadResolutionEvidenceResult{
		Status: aiapp.EvidenceStatusOK, Resolutions: items,
	}
}

func TestDeriveK8sWorkloadEventScopesKeepsClusterAndDedupes(t *testing.T) {
	resolution := k8sResolutionWith(
		aiapp.WorkloadResolution{
			PID: 1, Granularity: evidence.WorkloadGranularityWorkload,
			ClusterResourceID: "cr-1", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage", PodName: "usage-7d9f-abcde",
		},
		// 同一工作负载的第二个 pid：去重。
		aiapp.WorkloadResolution{
			PID: 2, Granularity: evidence.WorkloadGranularityWorkload,
			ClusterResourceID: "cr-1", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "usage", PodName: "usage-7d9f-fghij",
		},
		// 节点级解析不产生范围。
		aiapp.WorkloadResolution{
			PID: 3, Granularity: evidence.WorkloadGranularityNode, ClusterResourceID: "cr-1", NodeName: "node-1",
		},
		// 歧义解析不产生范围。
		aiapp.WorkloadResolution{
			PID: 4, Granularity: evidence.WorkloadGranularityWorkload, Ambiguous: true,
			ClusterResourceID: "cr-1", Namespace: "prod", WorkloadKind: "Deployment", WorkloadName: "billing",
		},
	)
	scopes := deriveK8sWorkloadEventScopes(resolution)
	if len(scopes) != 1 {
		t.Fatalf("only the unique unambiguous workload survives: %+v", scopes)
	}
	if scopes[0].ClusterResourceID != "cr-1" || scopes[0].Namespace != "prod" || scopes[0].WorkloadName != "usage" {
		t.Fatalf("scope keeps cluster identity: %+v", scopes[0])
	}
}

func TestDeriveK8sWorkloadEventScopesNilAndNonOK(t *testing.T) {
	if scopes := deriveK8sWorkloadEventScopes(nil); scopes != nil {
		t.Fatalf("nil resolution yields no scopes: %+v", scopes)
	}
	degraded := k8sResolutionWith()
	degraded.Status = aiapp.EvidenceStatusError
	if scopes := deriveK8sWorkloadEventScopes(degraded); scopes != nil {
		t.Fatalf("non-ok resolution yields no scopes: %+v", scopes)
	}
}

func TestCollectK8sWorkloadEventsSkipsWithoutScopes(t *testing.T) {
	collector := &PostgresCollector{}
	collector.SetK8sWorkloadEvents(NewK8sWorkloadEventsCollector(
		fakeK8sAccountResolver{snapshot: k8sTestSnapshot()}, fakeK8sCredResolver{},
		&fakeKubeClient{}, fakeK8sClusterLookup{}, fakeK8sAccess{}, 0, "",
	))
	result := collector.collectK8sWorkloadEvents(nil, "user-1", aiapp.PostgresEvidenceQuery{AccountID: "acc-1", To: 1000}, nil)
	if result == nil || result.Status != aiapp.EvidenceStatusSkipped {
		t.Fatalf("no resolution means skipped, not error: %+v", result)
	}
	// 端口未装配时证据缺席（nil），由覆盖度统一表达。
	bare := &PostgresCollector{}
	if got := bare.collectK8sWorkloadEvents(nil, "user-1", aiapp.PostgresEvidenceQuery{}, nil); got != nil {
		t.Fatalf("unwired port means absent evidence: %+v", got)
	}
}
